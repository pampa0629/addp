#pragma once

#include "workflow.hpp"

#include <string>
#include <sys/types.h>

namespace addp::supermap {

inline constexpr const char* sdx_preview_open = "table.preview_open_read_only";

bool is_sdx_preview_call(const std::string& operation, const addp::workflow::Json& params);

// This channel is used under the Runtime's existing operator mutex.
class SdxPreviewWorker final {
 public:
  SdxPreviewWorker() = default;
  ~SdxPreviewWorker();
  SdxPreviewWorker(const SdxPreviewWorker&) = delete;
  SdxPreviewWorker& operator=(const SdxPreviewWorker&) = delete;

  addp::workflow::Json invoke(const std::string& operation, const addp::workflow::Json& params);

 private:
  void start();
  void stop() noexcept;

  int socket_ = -1;
  pid_t pid_ = -1;
};

int run_sdx_preview_worker();

}  // namespace addp::supermap
