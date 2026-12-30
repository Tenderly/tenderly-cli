package payloads

import (
	"github.com/tenderly/tenderly-cli/model/actions"
)

type GetActionsForExtensionsResponse struct {
	Actions []actions.Action
}

// ActionVersionDeploy is the part of an action version that tells how its
// deploy is going.
type ActionVersionDeploy struct {
	// DeployRequested is true until the deploy ends.
	DeployRequested bool `json:"deployRequested"`
	// DeployError is set when the deploy failed.
	DeployError *string `json:"deployError"`
}

// ActionDeploy is the part of an action that tells which version is deployed.
type ActionDeploy struct {
	Status  string `json:"status"`
	Version struct {
		ID string `json:"id"`
	} `json:"version"`
}

// IsDeployed reports whether versionID is the deployed version of the action.
func (a ActionDeploy) IsDeployed(versionID string) bool {
	return a.Status == "DEPLOYED" && a.Version.ID == versionID
}
