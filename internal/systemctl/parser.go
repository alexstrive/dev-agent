package systemctl

import (
	"errors"
	"regexp"
	"strings"
)

type UnitStatus struct {
	ID            string `json:"unit"`
	LoadState     string `json:"load_state"`
	ActiveState   string `json:"active_state"`
	SubState      string `json:"sub_state"`
	UnitFileState string `json:"unit_file_state"`
	Description   string `json:"description"`
}

var unitNameRE = regexp.MustCompile(`^[A-Za-z0-9_.@:-]+$`)

func IsValidUnitName(unit string) bool {
	if strings.TrimSpace(unit) == "" {
		return false
	}
	if strings.Contains(unit, " ") {
		return false
	}
	if strings.Contains(unit, "/") || strings.Contains(unit, `\\`) {
		return false
	}
	return unitNameRE.MatchString(unit)
}

func ParseShowOutput(raw string) (UnitStatus, error) {
	if strings.TrimSpace(raw) == "" {
		return UnitStatus{}, errors.New("empty output")
	}

	status := UnitStatus{}
	lines := strings.Split(raw, "\n")
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 {
			continue
		}
		key := parts[0]
		value := parts[1]

		switch key {
		case "Id":
			status.ID = value
		case "LoadState":
			status.LoadState = value
		case "ActiveState":
			status.ActiveState = value
		case "SubState":
			status.SubState = value
		case "UnitFileState":
			status.UnitFileState = value
		case "Description":
			status.Description = value
		}
	}
	return status, nil
}
