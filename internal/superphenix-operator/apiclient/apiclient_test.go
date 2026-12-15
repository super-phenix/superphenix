package apiclient

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	adminclient "github.com/super-phenix/superphenix/pkg/superphenix-admin-client"
)

func TestSecretProvider(t *testing.T) {
	var gotSecret string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotSecret = r.Header.Get(adminclient.SecretHeader)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	reader := fake.NewClientBuilder().WithScheme(scheme).Build()
	key := types.NamespacedName{Name: "superphenix-api-admin", Namespace: "spx"}
	p := &SecretProvider{Reader: reader, URL: srv.URL, Secret: key, SecretKey: "admin-secret", Refresh: time.Nanosecond}
	ctx := context.Background()

	t.Run("secret missing", func(t *testing.T) {
		if _, err := p.Client(ctx); !errors.Is(err, ErrNotConfigured) {
			t.Fatalf("err = %v, want ErrNotConfigured", err)
		}
		if err := p.Ping(ctx); !errors.Is(err, ErrNotConfigured) {
			t.Fatalf("Ping err = %v, want ErrNotConfigured", err)
		}
	})

	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: key.Name, Namespace: key.Namespace},
		Data:       map[string][]byte{"admin-secret": []byte("first")},
	}
	if err := reader.Create(ctx, secret); err != nil {
		t.Fatal(err)
	}

	t.Run("secret created after startup", func(t *testing.T) {
		if err := p.Ping(ctx); err != nil || gotSecret != "first" {
			t.Fatalf("Ping = %v with secret %q, want nil with first", err, gotSecret)
		}
	})

	t.Run("secret rotated", func(t *testing.T) {
		secret.Data["admin-secret"] = []byte("second")
		if err := reader.Update(ctx, secret); err != nil {
			t.Fatal(err)
		}
		if err := p.Ping(ctx); err != nil || gotSecret != "second" {
			t.Fatalf("Ping = %v with secret %q, want nil with second", err, gotSecret)
		}
	})

	t.Run("secret deleted keeps the last one", func(t *testing.T) {
		if err := reader.Delete(ctx, secret); err != nil {
			t.Fatal(err)
		}
		if err := p.Ping(ctx); err != nil || gotSecret != "second" {
			t.Fatalf("Ping = %v with secret %q, want nil with second", err, gotSecret)
		}
	})
}

func TestSecretProviderStaticSecretAndMissingURL(t *testing.T) {
	if _, err := (&SecretProvider{StaticSecret: "s"}).Client(context.Background()); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("err = %v, want ErrNotConfigured without URL", err)
	}
	if _, err := (&SecretProvider{URL: "http://api", StaticSecret: "s"}).Client(context.Background()); err != nil {
		t.Fatalf("err = %v with a static secret", err)
	}
}
