package settings

import "testing"

func TestNoAutoDownloadDefaultAndExplicitValue(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want bool
	}{
		{name: "missing field", raw: `{}`, want: true},
		{name: "explicit automatic download", raw: `{"noAutoDownload":false}`},
		{name: "explicit hold", raw: `{"noAutoDownload":true}`, want: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := Parse([]byte(test.raw))
			if err != nil {
				t.Fatal(err)
			}
			if got.NoAutoDownload != test.want {
				t.Fatalf("NoAutoDownload = %v, want %v", got.NoAutoDownload, test.want)
			}
		})
	}
	if got := Defaults(); !got.NoAutoDownload {
		t.Fatalf("new install default has NoAutoDownload = false")
	}
}
