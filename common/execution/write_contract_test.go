package execution

import (
	"testing"

	"github.com/addp/common/models"
)

func TestBuildWriteContractFreezesTargetIdentity(t *testing.T) {
	contract, err := BuildWriteContract(7, []WriteContractOutput{{
		OutputID: "scene", TargetParentLocator: "addp://engine/2/path/results?type=directory",
		TargetName: "scene.glb", RequestedWriteMode: UserWriteModeCreate,
	}})
	if err != nil {
		t.Fatal(err)
	}
	outputs := contract["outputs"].([]WriteContractOutput)
	if outputs[0].TargetIdentityHash == "" || len(outputs[0].TargetIdentityHash) != 64 {
		t.Fatalf("target identity hash = %#v", outputs[0].TargetIdentityHash)
	}
	changed, err := BuildWriteContract(7, []WriteContractOutput{{
		OutputID: "scene", TargetParentLocator: "addp://engine/2/path/results?type=directory",
		TargetName: "other.glb", RequestedWriteMode: UserWriteModeCreate,
	}})
	if err != nil {
		t.Fatal(err)
	}
	if outputs[0].TargetIdentityHash == changed["outputs"].([]WriteContractOutput)[0].TargetIdentityHash {
		t.Fatal("different target identity reused the same hash")
	}
}

func TestFreezeAndRetryPreserveWriteContract(t *testing.T) {
	contract, err := BuildWriteContract(7, []WriteContractOutput{{
		OutputID: "scene", TargetParentLocator: "parent", TargetName: "scene.glb", RequestedWriteMode: UserWriteModeOverwrite,
	}})
	if err != nil {
		t.Fatal(err)
	}
	original := &TaskExecution{TenantID: 7}
	if err := FreezeWriteContract(original, contract); err != nil {
		t.Fatal(err)
	}
	if err := FreezeWriteContract(original, contract); err != nil {
		t.Fatal(err)
	}
	retry := &TaskExecution{TenantID: 7, ExecutionConfig: models.JSONMap{"write_contract": contract}}
	if err := ValidateRetryWriteContract(original, retry); err != nil {
		t.Fatal(err)
	}
	retry.ExecutionConfig["write_contract"].(models.JSONMap)["tenant_id"] = 8
	if err := ValidateRetryWriteContract(original, retry); err == nil {
		t.Fatal("retargeted retry accepted")
	}
}

func TestRecordUnknownReceiptRequiresReconciliation(t *testing.T) {
	item := &TaskExecution{}
	if err := RecordWriteReceipt(item, "scene", WriteReceipt{CommitState: WriteCommitUnknown}); err != nil {
		t.Fatal(err)
	}
	receipts := item.Metadata["write_receipts"].(models.JSONMap)
	receipt := receipts["scene"].(WriteReceipt)
	if receipt.ReconciliationStage != WriteReconciliationRequired {
		t.Fatalf("reconciliation stage = %q", receipt.ReconciliationStage)
	}
	if err := RecordWriteReceipt(item, "scene", WriteReceipt{CommitState: "bogus", ReconciliationStage: WriteReconciliationNone}); err == nil {
		t.Fatal("invalid receipt state accepted")
	}
}
