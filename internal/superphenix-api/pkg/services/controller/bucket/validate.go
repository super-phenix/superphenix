package bucket

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"

	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/config"

	"k8s.io/apimachinery/pkg/api/resource"
)

// defaultMaxMinifiedJSONLen caps policy/lifecycle JSON after minification when
// no limit is configured.
const defaultMaxMinifiedJSONLen = 5 * 1000

// maxNameOverrideLen is the longest prefix the bucket provisioner keeps
// as-is: it appends "-<uuid>" (37 chars) and S3 names are capped at 63.
const maxNameOverrideLen = 26

// nameOverrideRegexp follows the S3 naming rules, without dots.
var nameOverrideRegexp = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// ValidateNameOverride checks the optional friendly bucket name prefix.
func ValidateNameOverride(prefix string) error {
	if prefix == "" {
		return nil
	}
	if len(prefix) > maxNameOverrideLen {
		return fmt.Errorf("nameOverride must be at most %d characters", maxNameOverrideLen)
	}
	if !nameOverrideRegexp.MatchString(prefix) {
		return fmt.Errorf("nameOverride must contain only lowercase letters, digits and hyphens, and start with a letter or digit")
	}
	return nil
}

// maxMinifiedJSONLen returns the configured cap, or the default when unset.
func maxMinifiedJSONLen() int {
	if v := config.Global.ProductsConfig.S3.MaxMinifiedJSONLen; v > 0 {
		return v
	}
	return defaultMaxMinifiedJSONLen
}

// ValidateAndMinifyJSON returns the compacted JSON or an error if invalid or too long.
func ValidateAndMinifyJSON(field, raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, []byte(raw)); err != nil {
		return "", fmt.Errorf("%s is not valid JSON", field)
	}
	if max := maxMinifiedJSONLen(); buf.Len() > max {
		return "", fmt.Errorf("%s exceeds %d characters after minification (%d)", field, max, buf.Len())
	}
	return buf.String(), nil
}

// ValidateBucketConfig minifies policy/lifecycle in place and syntax-checks
// maxSize. The per-AZ caps are enforced by the AZ controller, which owns them.
func ValidateBucketConfig(c *BucketConfig) error {
	if c.MaxSize != "" {
		size, err := resource.ParseQuantity(c.MaxSize)
		if err != nil {
			return fmt.Errorf("maxSize is not a valid quantity")
		}
		if size.Sign() <= 0 {
			return fmt.Errorf("maxSize must be positive")
		}
	}

	policy, err := ValidateAndMinifyJSON("policy", c.Policy)
	if err != nil {
		return err
	}
	c.Policy = policy

	lifecycle, err := ValidateAndMinifyJSON("lifecycle", c.Lifecycle)
	if err != nil {
		return err
	}
	c.Lifecycle = lifecycle

	return nil
}
