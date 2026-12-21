package backup

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/appdir"
)

// Pica's automatic backups always carry sign-ins, sealed with the
// passphrase: the old autobackup.json signIns field is parsed only for
// compatibility and cannot turn them off in the status or in a backup.
func TestPicaAutoBackupAlwaysCarriesSignIns(t *testing.T) {
	autoHome(t)
	appdir.UseExecutable("")
	signIns(t)
	if err := os.WriteFile(autoPath(), []byte(`{"signIns":false,"passphrase":"pass phrase"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := LoadAuto()
	if err != nil {
		t.Fatal(err)
	}
	if c.SignIns {
		t.Fatalf("legacy signIns:false did not parse: %+v", c)
	}
	v := AutoStatus()
	if !v.On || !v.Passphrase || !v.SignIns {
		t.Fatalf("status with legacy signIns:false: %+v", v)
	}
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"signIns":true`) {
		t.Fatalf("status JSON does not report sign-ins included: %s", raw)
	}
	b, err := AutoTick(t0, "test")
	if err != nil || b == nil || !b.SignIns {
		t.Fatalf("backup with legacy signIns:false: %+v %v", b, err)
	}
	data, err := os.ReadFile(filepath.Join(AutoDefaultDir(), b.Name))
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range signInSecrets() {
		if strings.Contains(string(data), secret) {
			t.Fatalf("%q in the clear in the automatic backup", secret)
		}
	}
	var f autoFile
	if err := json.Unmarshal(data, &f); err != nil {
		t.Fatal(err)
	}
	if len(f.Sealed) == 0 || !f.HasSignIns {
		t.Fatalf("backup file: sealed=%d hasSignIns=%v", len(f.Sealed), f.HasSignIns)
	}
	opened, err := Open(f.Sealed, "pass phrase")
	if err != nil {
		t.Fatal(err)
	}
	if opened.SignIns == nil {
		t.Fatal("sealed automatic backup has no sign-ins")
	}
	signInsJSON, err := json.Marshal(opened.SignIns)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{fixtureClaudeRefresh, fixturePluginKey} {
		if !strings.Contains(string(signInsJSON), secret) {
			t.Errorf("%q isn't in the automatic backup's sign-ins", secret)
		}
	}
}
