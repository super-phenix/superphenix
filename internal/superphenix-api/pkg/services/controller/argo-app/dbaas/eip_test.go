package dbaas

import "testing"

func TestEipName(t *testing.T) {
	tests := []struct {
		name        string
		effectiveId string
		want        string
	}{
		{
			name:        "database effective ID",
			effectiveId: "spx-622eb9ec-9e05-5ef2-a49b-609f5c3bb779",
			want:        "postgres-spx-622eb9ec-9e05-5ef2-a49b-609f5c3bb779",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := EipName(tt.effectiveId); got != tt.want {
				t.Errorf("EipName() = %s, want %s", got, tt.want)
			}
		})
	}
}
