package validation

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestValidateDiskSize(t *testing.T) {
	tests := []struct {
		name        string
		gi          string
		want        string
		expectError bool
	}{
		{name: "minimum", gi: "1", want: "1Gi", expectError: false},
		{name: "former 5000 cap", gi: "5000", want: "5000Gi", expectError: false},
		{name: "above former cap", gi: "10240", want: "10Ti", expectError: false},
		{name: "maximum", gi: "8589934591", want: "8589934591Gi", expectError: false},
		{name: "explicit plus sign", gi: "+10", want: "10Gi", expectError: false},
		{name: "above maximum", gi: "8589934592", expectError: true},
		{name: "max int64", gi: "9223372036854775807", expectError: true},
		{name: "above int64", gi: "9223372036854775808", expectError: true},
		{name: "zero", gi: "0", expectError: true},
		{name: "negative", gi: "-1", expectError: true},
		{name: "empty", gi: "", expectError: true},
		{name: "unparseable", gi: "abc", expectError: true},
		{name: "unit suffix", gi: "10Gi", expectError: true},
		{name: "fraction", gi: "1.5", expectError: true},
		{name: "leading space", gi: " 10", expectError: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ValidateDiskSize(tt.gi)
			if tt.expectError {
				assert.ErrorIs(t, err, ErrInvalidDiskSize)
				return
			}
			assert.NoError(t, err)
			assert.Equal(t, tt.want, got.String())
		})
	}
}
