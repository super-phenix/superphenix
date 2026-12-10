package validation

import (
	"errors"
	"fmt"
	"math"
	"strconv"

	"k8s.io/apimachinery/pkg/api/resource"
)

// Disk size bounds in Gi. MaxDiskSizeGi is the largest size a resource.Quantity holds without clamping.
const (
	MinDiskSizeGi = 1
	MaxDiskSizeGi = math.MaxInt64 >> 30
)

// ErrInvalidDiskSize is wrapped by every error returned from ValidateDiskSize.
var ErrInvalidDiskSize = errors.New("invalid disk size")

// ValidateDiskSize parses a disk size in Gi and returns it as a quantity.
func ValidateDiskSize(gi string) (resource.Quantity, error) {
	v, err := strconv.ParseInt(gi, 10, 64)
	if err != nil || v < MinDiskSizeGi || v > MaxDiskSizeGi {
		return resource.Quantity{}, fmt.Errorf("%w: storage (%q) must be an integer between %d and %d Gi",
			ErrInvalidDiskSize, gi, MinDiskSizeGi, MaxDiskSizeGi)
	}

	return *resource.NewQuantity(v<<30, resource.BinarySI), nil
}
