package projection

import (
	"fmt"
	"strings"
)

// UpgradeMode says what the process does by itself when a release changes the database or the projection.
type UpgradeMode string

const (
	// UpgradeAuto says the server migrates before it starts, and the server rebuilds in the background.
	UpgradeAuto UpgradeMode = "auto"
	// UpgradeSchemaManual says the operator runs the migration; the server still rebuilds in the background.
	UpgradeSchemaManual UpgradeMode = "schema-manual"
	// UpgradeManual says nothing is automatic.
	UpgradeManual UpgradeMode = "manual"
)

// UpgradeModeVar is the environment variable that holds the upgrade mode.
const UpgradeModeVar = "CTXFLOW_UPGRADE_MODE"

// ParseUpgradeMode reads the value of CTXFLOW_UPGRADE_MODE: auto when unset (the default of the image and of the
// binary), an error for any unknown value.
func ParseUpgradeMode(raw string) (UpgradeMode, error) {
	switch mode := UpgradeMode(strings.TrimSpace(raw)); mode {
	case "":
		return UpgradeAuto, nil
	case UpgradeAuto, UpgradeSchemaManual, UpgradeManual:
		return mode, nil
	}
	return "", fmt.Errorf("%s must be one of: auto, schema-manual, manual", UpgradeModeVar)
}

// pendingCap is the most chains a status counts; one more is listed to know that there are more.
const pendingCap = 1000
