#include "workspace_inspect.hpp"
#include "runtime_access.hpp"
#include "supermap_runtime.hpp"

#include "Map/UGLayer.h"
#include "Toolkit/UGMarkup.h"
#include "Workspace/UGWorkspace.h"
#include <openssl/evp.h>

#include <algorithm>
#include <array>
#include <fstream>
#include <map>
#include <memory>
#include <set>
#include <stdexcept>

namespace addp::supermap {
namespace {
using UGC::UGLayer;
using UGC::UGMarkup;
using UGC::UGString;

// The SDK dispatches this XML callback instead of opening workspace
// datasources. Direct operators and DAG execution share the runtime bridge's
// SDK mutex.
UGString *connection_definitions = nullptr;
void UGSTDCALL capture_connections(UGString *xml) {
  *connection_definitions = *xml;
}

struct DefinitionRead {
  UGString definitions;
  UGC::DatasourcesXMLProc previous = UGC::UGDataSources::g_DatasourcesFromXML;
  DefinitionRead() {
    connection_definitions = &definitions;
    UGC::UGDataSources::g_DatasourcesFromXML = capture_connections;
  }
  ~DefinitionRead() {
    UGC::UGDataSources::g_DatasourcesFromXML = previous;
    connection_definitions = nullptr;
  }
};

std::string child(UGMarkup &xml, const UGC::UGchar *name) {
  xml.ResetChildPos();
  return xml.FindChildElem(name) ? to_utf8(xml.GetChildData()) : "";
}

// Resolve on the managed export one component at a time, including components
// before "..". An alias or a link must never establish another DataItem's
// identity.
bool managed_regular_file(const std::filesystem::path &root,
                          const std::filesystem::path &relative) {
  if (relative.empty() || relative.is_absolute())
    return false;
  auto current = root;
  for (const auto &part : relative) {
    if (part == ".")
      continue;
    if (part == "..") {
      if (current == root)
        return false;
      current = current.parent_path();
      continue;
    }
    current /= part;
    std::error_code error;
    const auto status = std::filesystem::symlink_status(current, error);
    if (error || !std::filesystem::exists(status) ||
        std::filesystem::is_symlink(status))
      return false;
  }
  std::error_code error;
  return std::filesystem::is_regular_file(current, error);
}

std::map<std::string, Json>
udb_connections(const UGString &definitions, const std::filesystem::path &root,
                const std::filesystem::path &workspace_dir) {
  UGMarkup xml(definitions);
  std::map<std::string, Json> sources;
  if (!xml.FindElem(_U("sml:DataSources")) || !xml.IntoElem())
    throw std::runtime_error("workspace datasource definitions unavailable");
  while (xml.FindElem(_U("sml:DataSource"))) {
    if (child(xml, _U("sml:EngineType")) != std::to_string(UGC::UDB))
      continue;
    auto path = child(xml, _U("sml:Server"));
    std::replace(path.begin(), path.end(), '\\', '/');
    const std::filesystem::path reference(path);
    if (reference.is_absolute() || path.find(':') != std::string::npos ||
        !managed_regular_file(root, workspace_dir / reference))
      continue;
    const auto alias = child(xml, _U("sml:Alias"));
    xml.ResetChildPos();
    if (!xml.FindChildElem(_U("sml:Options")) || !xml.IntoElem())
      throw std::runtime_error("missing UDB connection options");
    const auto mode = child(xml, _U("sml:ReadOnly"));
    xml.OutOfElem();
    if (alias.empty() || path.empty() || (mode != "TRUE" && mode != "FALSE") ||
        !sources
             .emplace(alias,
                      Json{{"file", path}, {"read_only", mode == "TRUE"}})
             .second)
      throw std::runtime_error("invalid UDB connection definition");
  }
  return sources;
}

Json map_sources(UGC::UGMapStorage &map,
                 const std::map<std::string, Json> &sources) {
  Json result{{"name", to_utf8(map.GetName())},
              {"sources", Json::array()},
              {"resolved", false}};
  UGMarkup xml(map.GetXML());
  if (!xml.FindElem(_U("sml:Map")) || !xml.IntoElem() ||
      !xml.FindElem(_U("sml:Layers")) || !xml.IntoElem())
    return result;
  std::map<std::string, std::set<std::string>> datasets;
  while (xml.FindElem(_U("sml:Layer"))) {
    const auto type = child(xml, _U("sml:LayerType"));
    if (type == std::to_string(UGLayer::UG_Layer_Group))
      continue; // Flat group header in the native map definition.
    if (type != std::to_string(UGLayer::UG_Layer_Normal) &&
        type != std::to_string(UGLayer::UG_Layer_NetworkLine) &&
        type != std::to_string(UGLayer::UG_Layer_NetworkPoint))
      return result;
    const auto alias = child(xml, _U("sml:DataSourceAlias"));
    const auto dataset = child(xml, _U("sml:DatasetName"));
    if (!sources.count(alias) || dataset.empty())
      return result;
    datasets[alias].insert(dataset);
  }
  for (const auto &[alias, names] : datasets) {
    Json source = sources.at(alias);
    source["alias"] = alias;
    source["datasets"] = names;
    result["sources"].push_back(std::move(source));
  }
  result["resolved"] = !datasets.empty();
  return result;
}

// Hash the same private document the SDK inspects, even if the source is
// replaced.
std::string document_digest(const std::filesystem::path &path) {
  std::ifstream input(path, std::ios::binary);
  std::unique_ptr<EVP_MD_CTX, decltype(&EVP_MD_CTX_free)> hash(EVP_MD_CTX_new(),
                                                               EVP_MD_CTX_free);
  if (!input || !hash ||
      EVP_DigestInit_ex(hash.get(), EVP_sha256(), nullptr) != 1)
    throw std::runtime_error("cannot start workspace digest");
  std::array<char, 65536> block;
  while (input) {
    input.read(block.data(), block.size());
    if (EVP_DigestUpdate(hash.get(), block.data(), input.gcount()) != 1)
      throw std::runtime_error("cannot hash workspace");
  }
  std::array<unsigned char, EVP_MAX_MD_SIZE> bytes;
  unsigned int size = 0;
  if (!input.eof() || input.bad() ||
      EVP_DigestFinal_ex(hash.get(), bytes.data(), &size) != 1)
    throw std::runtime_error("workspace digest failed");
  std::string hex;
  const std::string digits = "0123456789abcdef";
  for (unsigned int i = 0; i < size; ++i) {
    hex.push_back(digits[bytes[i] >> 4]);
    hex.push_back(digits[bytes[i] & 15]);
  }
  return hex;
}
} // namespace

Json inspect_workspace(const Json &params) {
  const auto &plan = params.at("access_plan");
  const auto &source = plan.at("source");
  if (plan.at("schema_version") != "addp.workflow.access-plan/v1" ||
      source.at("kind") != "file" || source.at("format") != "smwu")
    throw std::invalid_argument(
        "workspace.inspect requires a SMWU file source");
  const auto &access = source.at("access");
  const std::filesystem::path export_path =
      access.at("export_path").get<std::string>();
  if (!export_path.is_absolute() ||
      access.at("server").get<std::string>().empty())
    throw std::invalid_argument(
        "workspace.inspect requires a managed NFS export");
  auto export_access = access;
  export_access["path"] = export_path.string();
  const auto root = std::filesystem::canonical(resolve_workflow_mounted_path(export_access));
  const auto relative =
      std::filesystem::path(access.at("path").get<std::string>())
          .lexically_relative(export_path);
  if (!managed_regular_file(root, relative))
    throw std::runtime_error(
        "workspace is not a regular file in the managed export");
  auto snapshot = make_workflow_temporary_file("definition.smwu");
  std::filesystem::copy_file(root / relative, snapshot.path());
  const auto sha = document_digest(snapshot.path());
  DefinitionRead read;
  UGC::UGWorkspace workspace(false);
  if (!workspace.Open(to_ug_string(snapshot.path().string())) ||
      workspace.m_DataSources.GetCount() != 0)
    throw std::runtime_error("cannot inspect workspace definitions");
  const auto sources =
      udb_connections(read.definitions, root, relative.parent_path());
  Json maps = Json::array();
  for (int i = 0; i < workspace.m_MapStorages.GetCount(); ++i)
    maps.push_back(map_sources(*workspace.m_MapStorages.GetMapAt(i), sources));
  return Json{{"workspace_sha256", sha}, {"maps", std::move(maps)}};
}
} // namespace addp::supermap
