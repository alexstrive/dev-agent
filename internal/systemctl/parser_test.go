package systemctl_test

import (
	"testing"

	"dev-agent/internal/systemctl"
)

func TestIsValidUnitName(t *testing.T) {
	valid := []string{"nginx.service", "sshd.service", "foo@bar.service", "dbus-org.freedesktop.resolve1.service"}
	for _, v := range valid {
		if !systemctl.IsValidUnitName(v) {
			t.Fatalf("expected valid unit name: %s", v)
		}
	}

	invalid := []string{"", "bad unit.service", "a;rm.service", "a|b.service", "$(id).service", "../../etc/passwd"}
	for _, v := range invalid {
		if systemctl.IsValidUnitName(v) {
			t.Fatalf("expected invalid unit name: %s", v)
		}
	}
}

func TestParseShowOutput(t *testing.T) {
	raw := "Id=nginx.service\nLoadState=loaded\nActiveState=active\nSubState=running\nUnitFileState=enabled\nDescription=Nginx web server\n"
	status, err := systemctl.ParseShowOutput(raw)
	if err != nil {
		t.Fatalf("ParseShowOutput returned error: %v", err)
	}
	if status.ID != "nginx.service" || status.ActiveState != "active" || status.SubState != "running" {
		t.Fatalf("unexpected parsed status: %+v", status)
	}
}
