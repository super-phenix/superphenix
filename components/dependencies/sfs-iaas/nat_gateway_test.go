package sfsiaas_test

import (
	"bytes"
	"io"
	"os/exec"
	"reflect"
	"testing"

	"k8s.io/apimachinery/pkg/util/yaml"
)

func TestNatGatewaySpeakerMetrics(t *testing.T) {
	tests := []struct {
		name        string
		values      string
		want        []string
		checkFields bool
	}{
		{"default speaker", `bgpSpeaker: '{"enabled":true,"asn":65500,"neighbors":["10.0.0.1"],"password":"a: b","extraArgs":["-v5","--enable-metrics=true"]}'`, []string{"--enable-metrics=false", "-v5", "--enable-metrics=true"}, true},
		{"default speaker without arguments", `bgpSpeaker: '{"enabled":false}'`, []string{"--enable-metrics=false"}, false},
		{"subnet speaker", "bgpSpeaker: '{\"enabled\":false}'\nsubnets:\n  test:\n    natGateway:\n      bgpSpeaker:\n        enabled: true\n        asn: 65500\n        neighbors: [\"10.0.0.1\"]\n        password: 'a: b'\n        extraArgs: [\"-v3\"]", []string{"--enable-metrics=false", "-v3"}, true},
		{"subnet speaker without arguments", "subnets:\n  test:\n    natGateway:\n      bgpSpeaker:\n        enabled: true", []string{"--enable-metrics=false"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := exec.Command("helm", "template", "test", ".", "--show-only", "templates/network/subnets.yaml", "-f", "-", "--set", "location=az,subnets.test.location=az,subnets.test.vpc=vpc,subnets.test.name=test,subnets.test.cidrBlock=10.0.0.0/24,subnets.test.natGateway.enabled=true,subnets.test.natGateway.lanIP=10.0.0.1")
			cmd.Stdin = bytes.NewBufferString(tt.values)
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			output, err := cmd.Output()
			if err != nil {
				t.Fatalf("helm template: %v\n%s", err, stderr.String())
			}
			decoder := yaml.NewYAMLOrJSONDecoder(bytes.NewReader(output), 4096)
			for {
				var resource struct {
					Kind string `json:"kind"`
					Spec struct {
						BgpSpeaker struct {
							Enabled   bool     `json:"enabled"`
							ASN       int      `json:"asn"`
							Neighbors []string `json:"neighbors"`
							Password  string   `json:"password"`
							ExtraArgs []string `json:"extraArgs"`
						} `json:"bgpSpeaker"`
					} `json:"spec"`
				}
				if err := decoder.Decode(&resource); err == io.EOF {
					t.Fatal("no VpcNatGateway rendered")
				} else if err != nil {
					t.Fatalf("decode rendered resource: %v", err)
				}
				if resource.Kind == "VpcNatGateway" {
					if !reflect.DeepEqual(resource.Spec.BgpSpeaker.ExtraArgs, tt.want) {
						t.Errorf("speaker args = %v, want %v", resource.Spec.BgpSpeaker.ExtraArgs, tt.want)
					}
					if speaker := resource.Spec.BgpSpeaker; tt.checkFields && (!speaker.Enabled || speaker.ASN != 65500 || !reflect.DeepEqual(speaker.Neighbors, []string{"10.0.0.1"}) || speaker.Password != "a: b") {
						t.Errorf("speaker fields not preserved: %+v", speaker)
					}
					break
				}
			}
		})
	}
}
