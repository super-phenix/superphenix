package dbaas

import (
	"encoding/json"
	"testing"
)

func TestUpdateDBaaSSpecResolve(t *testing.T) {
	tests := []struct {
		name   string
		body   string
		stored bool
		want   bool
	}{
		{name: "omitted keeps enabled", body: `{"version":"17.6","instances":3}`, stored: true, want: true},
		{name: "omitted keeps disabled", body: `{"version":"17.6","instances":3}`},
		{name: "disable", body: `{"version":"17.6","instances":3,"externalAccess":false}`, stored: true},
		{name: "enable", body: `{"version":"17.6","instances":3,"externalAccess":true}`, want: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var update UpdateDBaaSSpec
			if err := json.Unmarshal([]byte(tt.body), &update); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			want := DBaaSSpec{Version: "17.6", Instances: 3, ExternalAccess: tt.want}
			if got := update.Resolve(DBaaSSpec{Version: "17.5", Instances: 1, ExternalAccess: tt.stored}); got != want {
				t.Errorf("Resolve() = %+v, want %+v", got, want)
			}
		})
	}
}
