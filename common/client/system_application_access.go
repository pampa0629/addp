package client

import (
	"context"
	"fmt"
	"net/http"
)

type ApplicationOption struct {
	ID      uint   `json:"id,string"`
	Name    string `json:"name"`
	Active  bool   `json:"active"`
	Granted bool   `json:"granted"`
}

func (r APIConsumerServiceReference) Valid() bool {
	return (r.ServiceType == "map" || r.ServiceType == "query") && r.ServiceID > 0
}

func (r APIConsumerServiceReference) applicationPath() string {
	return fmt.Sprintf("/api/v1/system/service-applications/%s/%d", r.ServiceType, r.ServiceID)
}

func (c *SystemServiceClient) ServiceApplications(ctx context.Context, ref APIConsumerServiceReference) ([]ApplicationOption, error) {
	var result []ApplicationOption
	err := c.doTenantJSON(ctx, http.MethodGet, ref.applicationPath(), nil, &result)
	return result, err
}

func (c *SystemServiceClient) SetApplicationGrant(ctx context.Context, ref APIConsumerServiceReference, id uint, grant bool) error {
	method := http.MethodDelete
	if grant {
		method = http.MethodPut
	}
	return c.doTenantJSON(ctx, method, fmt.Sprintf("%s/%d", ref.applicationPath(), id), nil, nil)
}

func (info *APIConsumerCredentialValidationResponse) Allows(ref APIConsumerServiceReference) bool {
	for _, grant := range info.ServiceGrants {
		if grant == ref {
			return true
		}
	}
	return false
}
