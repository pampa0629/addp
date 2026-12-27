package service

import (
	"os"
	"strings"

	"github.com/addp/security/internal/models"
)

const (
	managerProtectionOwner   = "manager"
	developProtectionOwner   = "develop"
	serviceProtectionOwner   = "service"
	transferProtectionOwner  = "transfer"
	graphProtectionOwner     = "graph"
	knowledgeProtectionOwner = "knowledge"

	managerPreviewAction     = "preview"
	managerProfileAction     = "profile"
	managerSearchIndexAction = "search_index"
	developQueryAction       = "query"
	serviceExecuteAction     = "service_execute"
	transferExportAction     = "export"
	graphReadAction          = "graph_read"
	knowledgeIndexAction     = "index"
	knowledgeReadAction      = "read"
)

type protectionOwnerContract struct {
	owner       string
	fieldAction string
}

// requiredProtectionOwnerContracts is the single Security-owned source of
// truth for enrollment activation owners and their primary structured-field action, if supported.
// Keep the order stable because projection changes are append-only.
var requiredProtectionOwnerContracts = [...]protectionOwnerContract{
	{owner: developProtectionOwner, fieldAction: developQueryAction},
	{owner: managerProtectionOwner, fieldAction: managerPreviewAction},
	{owner: serviceProtectionOwner, fieldAction: serviceExecuteAction},
	{owner: transferProtectionOwner, fieldAction: transferExportAction},
	{owner: graphProtectionOwner},
}

var optionalProtectionOwnerContracts = [...]protectionOwnerContract{
	{owner: knowledgeProtectionOwner},
}

func allRequiredProtectionOwners() []string {
	contracts := requiredProtectionContracts()
	owners := make([]string, 0, len(contracts))
	for _, contract := range contracts {
		owners = append(owners, contract.owner)
	}
	return owners
}

func requiredProtectionContracts() []protectionOwnerContract {
	contracts := make([]protectionOwnerContract, 0, len(requiredProtectionOwnerContracts)+len(optionalProtectionOwnerContracts))
	contracts = append(contracts, requiredProtectionOwnerContracts[:]...)
	for _, optional := range optionalProtectionOwnerContracts {
		if protectionOwnerEnabled(optional.owner) {
			contracts = append(contracts, optional)
		}
	}
	return contracts
}

func protectionOwnerEnabled(owner string) bool {
	for _, configured := range strings.Split(os.Getenv("ADDP_SECURITY_PROTECTION_OWNERS"), ",") {
		if strings.TrimSpace(configured) == owner {
			return true
		}
	}
	return false
}

func isRequiredOwner(owner string) bool {
	_, exists := requiredProtectionOwnerContract(owner)
	return exists
}

func validPolicyBinding(owner, action string) bool {
	contract, exists := requiredProtectionOwnerContract(owner)
	return exists && contract.fieldAction != "" && action == contract.fieldAction
}

func requiredProtectionOwnerContract(owner string) (protectionOwnerContract, bool) {
	for _, contract := range requiredProtectionContracts() {
		if contract.owner == owner {
			return contract, true
		}
	}
	return protectionOwnerContract{}, false
}

func supportedPolicyScopes() []models.ProtectionPolicyScope {
	scopes := make([]models.ProtectionPolicyScope, 0, len(requiredProtectionOwnerContracts))
	for _, contract := range requiredProtectionOwnerContracts {
		if contract.fieldAction != "" {
			scopes = append(scopes, models.ProtectionPolicyScope{ConsumerOwner: contract.owner, Action: contract.fieldAction})
		}
	}
	return scopes
}
