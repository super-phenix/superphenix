package natGateway

import (
	"context"
	"errors"
	"reflect"
	"testing"

	v1 "github.com/kubeovn/kube-ovn/pkg/apis/kubeovn/v1"
	"github.com/super-phenix/superphenix/internal/superphenix-controller/internal/gc/resources/testhelper"
	"github.com/super-phenix/superphenix/internal/superphenix-controller/pkg/config"
	"k8s.io/apimachinery/pkg/runtime"
	clienttesting "k8s.io/client-go/testing"
)

func TestCreateNatGatewayDisablesSpeakerMetrics(t *testing.T) {
	oldClient, oldConfig := config.KubeOvnClient, config.Global
	t.Cleanup(func() { config.KubeOvnClient, config.Global = oldClient, oldConfig })

	for _, args := range [][]string{nil, {"-v5", "--enable-metrics=true"}} {
		fake := testhelper.NewFakeKubeOvnClientset()
		config.KubeOvnClient = fake
		config.Global.ProductsConfig.NatGatewayDefault.BgpSpeaker.ExtraArgs = args
		stop := errors.New("stop after capturing gateway")
		var gateway *v1.VpcNatGateway
		fake.PrependReactor("create", "vpc-nat-gateways", func(action clienttesting.Action) (bool, runtime.Object, error) {
			gateway = action.(clienttesting.CreateAction).GetObject().(*v1.VpcNatGateway)
			return true, nil, stop
		})

		if err := CreateNatGateway(context.Background(), CreateNatGwInfo{}); !errors.Is(err, stop) {
			t.Fatalf("CreateNatGateway error = %v, want %v", err, stop)
		}
		want := append(append([]string{}, args...), "--enable-metrics=false")
		if !reflect.DeepEqual(gateway.Spec.BgpSpeaker.ExtraArgs, want) {
			t.Errorf("speaker args = %v, want %v", gateway.Spec.BgpSpeaker.ExtraArgs, want)
		}
		if !reflect.DeepEqual(config.Global.ProductsConfig.NatGatewayDefault.BgpSpeaker.ExtraArgs, args) {
			t.Error("creation modified configured speaker arguments")
		}
	}
}
