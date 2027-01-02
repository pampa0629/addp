package executor

import (
	"bytes"
	"os/exec"
	"testing"

	"github.com/addp/common/dataprotection"
)

func TestDocumentSnapshotContract(t *testing.T) {
	for _, text := range []string{"正文", "甲\ue000乙", "A&B", "<x>", "甲\u2028乙", "甲\u2029乙"} {
		expected, err := dataprotection.DocumentTextSnapshotHashV2(text, false, "reader/v1", "nfc/v1")
		must(t, err)
		sample, err := dataprotection.DocumentTextSnapshotHash(text, false)
		must(t, err)
		// The Go workspace runs before any module venv is installed. Exclude
		// site packages and PYTHONPATH so local installations cannot mask drift.
		cmd := exec.CommandContext(t.Context(), "python3", "-E", "-S", "-B", "-c", `import sys
from document_snapshot import snapshot_hash
print(snapshot_hash(sys.stdin.buffer.read().decode(), False, "reader/v1", "nfc/v1"))`)
		cmd.Dir = ".."
		cmd.Stdin = bytes.NewReader([]byte(text))
		got, err := cmd.Output()
		must(t, err)
		if digest := string(bytes.TrimSpace(got)); digest != expected || digest == sample {
			t.Error("Knowledge snapshot must match Common v2 only")
		}
	}
}
