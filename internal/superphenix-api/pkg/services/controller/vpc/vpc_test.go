package vpc

import (
	"errors"
	"testing"
)

func TestControllerUpdateBody(t *testing.T) {
	routes := []StaticRoute{{CIDR: "10.33.0.0/16", NextHopIP: "169.254.10.1", RouteTable: "rt1"}}
	peerings := &[]PeeringInput{{Type: "internal", VPC: "beta"}}

	tests := []struct {
		name            string
		body            UpdateVPCBody
		subnets, vpcs   bool
		wantNil         bool
		wantErr         error
		wantRoutes      int // -1 when the static routes are not sent
		wantPeeringsSet bool
	}{
		{name: "nothing readable", body: UpdateVPCBody{StaticRoutes: routes}, wantNil: true},
		{name: "routes replace the current ones", body: UpdateVPCBody{StaticRoutes: routes}, subnets: true, vpcs: true, wantRoutes: 1},
		{name: "absent routes clear them", body: UpdateVPCBody{}, subnets: true, vpcs: true, wantRoutes: 0},
		{name: "peerings without subnet read keep the routes", body: UpdateVPCBody{Peerings: peerings}, vpcs: true, wantRoutes: -1, wantPeeringsSet: true},
		{name: "peerings without routes keep the routes", body: UpdateVPCBody{Peerings: peerings}, subnets: true, vpcs: true, wantRoutes: -1, wantPeeringsSet: true},
		{name: "peerings and empty routes clear the routes", body: UpdateVPCBody{StaticRoutes: []StaticRoute{}, Peerings: peerings}, subnets: true, vpcs: true, wantRoutes: 0, wantPeeringsSet: true},
		{name: "peerings and routes", body: UpdateVPCBody{StaticRoutes: routes, Peerings: peerings}, subnets: true, vpcs: true, wantRoutes: 1, wantPeeringsSet: true},
		{name: "peerings refused without VPC read", body: UpdateVPCBody{Peerings: peerings}, subnets: true, wantErr: errPeeringsForbidden},
		{name: "empty peerings remove them", body: UpdateVPCBody{Peerings: &[]PeeringInput{}}, vpcs: true, wantRoutes: -1, wantPeeringsSet: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := controllerUpdateBody(tt.body, tt.subnets, tt.vpcs)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("error = %v, want %v", err, tt.wantErr)
			}
			if tt.wantErr != nil {
				return
			}
			if tt.wantNil {
				if got != nil {
					t.Fatalf("body = %+v, want nil", got)
				}
				return
			}
			if got == nil {
				t.Fatal("body is nil")
			}
			if tt.wantRoutes < 0 && got.StaticRoutes != nil || tt.wantRoutes >= 0 && (got.StaticRoutes == nil || len(*got.StaticRoutes) != tt.wantRoutes) {
				t.Errorf("static routes = %v, want %d", got.StaticRoutes, tt.wantRoutes)
			}
			if (got.Peerings != nil) != tt.wantPeeringsSet {
				t.Errorf("peerings = %v, want set %v", got.Peerings, tt.wantPeeringsSet)
			}
		})
	}
}
