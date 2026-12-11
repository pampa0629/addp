#include "sdx_preview_worker.hpp"

#include "table_session_runtime.hpp"

#include <Toolkit/UGErrorObj.h>
#include <Toolkit/UGLicense.h>
#include <cerrno>
#include <csignal>
#include <cstdint>
#include <cstdlib>
#include <limits>
#include <spawn.h>
#include <stdexcept>
#include <sys/socket.h>
#include <sys/wait.h>
#include <unistd.h>
#include <utility>

extern char** environ;

namespace addp::supermap {
namespace {

using addp::workflow::Json;

constexpr const char* worker_unavailable = "SDX read-only preview process is unavailable";

bool receive_bytes(int socket, void* data, std::size_t size) {
  auto* cursor = static_cast<char*>(data);
  std::size_t received = 0;
  while (received != size) {
    const auto count = recv(socket, cursor + received, size - received, 0);
    if (count > 0) {
      received += static_cast<std::size_t>(count);
    } else if (count == 0 && received == 0) {
      return false;
    } else if (count >= 0 || errno != EINTR) {
      throw std::runtime_error(worker_unavailable);
    }
  }
  return true;
}

void send_bytes(int socket, const void* data, std::size_t size) {
  const auto* cursor = static_cast<const char*>(data);
  while (size != 0) {
    const auto count = send(socket, cursor, size, MSG_NOSIGNAL);
    if (count > 0) {
      cursor += count;
      size -= static_cast<std::size_t>(count);
    } else if (count >= 0 || errno != EINTR) {
      throw std::runtime_error(worker_unavailable);
    }
  }
}

void send_message(int socket, const Json& value) {
  const std::string data = value.dump();
  if (data.size() > std::numeric_limits<std::uint32_t>::max()) {
    throw std::runtime_error("SDX preview message is too large");
  }
  const auto size = static_cast<std::uint32_t>(data.size());
  send_bytes(socket, &size, sizeof(size));
  send_bytes(socket, data.data(), data.size());
}

bool receive_message(int socket, Json& value) {
  std::uint32_t size = 0;
  if (!receive_bytes(socket, &size, sizeof(size))) {
    return false;
  }
  std::string data(size, '\0');
  if (!receive_bytes(socket, data.data(), data.size())) {
    throw std::runtime_error(worker_unavailable);
  }
  value = Json::parse(data);
  return true;
}

}  // namespace

bool is_sdx_preview_call(const std::string& operation, const Json& params) {
  if (operation == sdx_preview_open) {
    return true;
  }
  if (operation != "table.read_batch" && operation != "table.read_close") {
    return false;
  }
  const auto id = params.find("session_id");
  return id != params.end() && id->is_string() &&
      id->get_ref<const std::string&>().rfind("preview-", 0) == 0;
}

SdxPreviewWorker::~SdxPreviewWorker() { stop(); }

void SdxPreviewWorker::start() {
  int sockets[2];
  if (socketpair(AF_UNIX, SOCK_STREAM | SOCK_CLOEXEC, 0, sockets) != 0) {
    throw std::runtime_error(worker_unavailable);
  }
  constexpr timeval timeout{30, 0};
  if (setsockopt(sockets[0], SOL_SOCKET, SO_RCVTIMEO, &timeout, sizeof(timeout)) != 0 ||
      setsockopt(sockets[0], SOL_SOCKET, SO_SNDTIMEO, &timeout, sizeof(timeout)) != 0) {
    close(sockets[0]);
    close(sockets[1]);
    throw std::runtime_error(worker_unavailable);
  }

  posix_spawn_file_actions_t actions;
  int status = posix_spawn_file_actions_init(&actions);
  if (status == 0) {
    status = posix_spawn_file_actions_adddup2(&actions, sockets[1], STDIN_FILENO);
    if (status == 0) {
      char program[] = "/proc/self/exe";
      char mode[] = "--sdx-preview-worker";
      char* args[] = {program, mode, nullptr};
      status = posix_spawn(&pid_, program, &actions, nullptr, args, environ);
    }
    posix_spawn_file_actions_destroy(&actions);
  }
  close(sockets[1]);
  if (status != 0) {
    close(sockets[0]);
    pid_ = -1;
    throw std::runtime_error(worker_unavailable);
  }
  socket_ = sockets[0];
}

void SdxPreviewWorker::stop() noexcept {
  if (socket_ != -1) {
    close(socket_);
    socket_ = -1;
  }
  if (pid_ != -1) {
    kill(pid_, SIGKILL);
    while (waitpid(pid_, nullptr, 0) == -1 && errno == EINTR) {}
    pid_ = -1;
  }
}

Json SdxPreviewWorker::invoke(const std::string& operation, const Json& params) {
  if (pid_ != -1 && operation == sdx_preview_open && waitpid(pid_, nullptr, WNOHANG) == pid_) {
    pid_ = -1;
    stop();
  }
  if (socket_ == -1) {
    if (operation != sdx_preview_open) {
      throw std::runtime_error(worker_unavailable);
    }
    start();
  }
  Json response;
  try {
    send_message(socket_, {{"operation", operation}, {"params", params}});
    if (!receive_message(socket_, response)) {
      throw std::runtime_error(worker_unavailable);
    }
  } catch (const std::exception&) {
    stop();
    throw std::runtime_error(worker_unavailable);
  }
  if (response.contains("invalid")) {
    throw std::invalid_argument(response.at("invalid").get<std::string>());
  }
  if (response.contains("error")) {
    throw std::runtime_error(response.at("error").get<std::string>());
  }
  return std::move(response.at("result"));
}

int run_sdx_preview_worker() {
  if (setenv("PGOPTIONS", "-c default_transaction_read_only=on", 1) != 0) {
    return 1;
  }
  UGC::UGErrorObj::GetInstance().Startup();
  if (!UGC::UGLicense::VerifyLicense(UGLicense_iObjectsCppCore)) {
    return 1;
  }
  TableSessionRuntime sessions(true);
  Json request;
  while (receive_message(STDIN_FILENO, request)) {
    Json response;
    try {
      const auto operation = request.at("operation").get<std::string>();
      const auto& params = request.at("params");
      if (!is_sdx_preview_call(operation, params)) {
        throw std::invalid_argument("operation is outside the SDX preview process");
      }
      response = {{"result", sessions.invoke(operation, params)}};
    } catch (const std::invalid_argument& error) {
      response = {{"invalid", error.what()}};
    } catch (const std::exception& error) {
      response = {{"error", error.what()}};
    }
    send_message(STDIN_FILENO, response);
  }
  return 0;
}

}  // namespace addp::supermap
