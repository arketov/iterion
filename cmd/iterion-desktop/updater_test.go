//go:build desktop

package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/arketov/iterion/cmd/iterion-desktop/updatesig"
)

// upstreamUpdaterPublicKeyPEM is the updater key upstream embeds in
// updatesig. Its private half belongs to upstream, so trusting it makes this
// build accept upstream releases as updates.
const upstreamUpdaterPublicKeyPEM = `-----BEGIN PUBLIC KEY-----
MHYwEAYHKoZIzj0CAQYFK4EEACIDYgAEv3bVW18KdQFWAkcGLssCdlfp4HjobJuE
VMorcCfIr3+h5dUQDymvv5nbxq7GFNd/G5gCNTnZc3kXq8+Z+NAlZhkImyVD9WFf
RGo0abIkPMVhi/Vn92q/DFpM/URp6LTr
-----END PUBLIC KEY-----
`

// TestUpdaterPublicKey_NotUpstream guards the trust anchor of the update
// channel: the embedded key must never be upstream's. Empty means "no update
// channel"; a non-empty key must parse.
func TestUpdaterPublicKey_NotUpstream(t *testing.T) {
	if strings.TrimSpace(updatesig.PublicKeyPEM) == strings.TrimSpace(upstreamUpdaterPublicKeyPEM) {
		t.Fatal("updatesig.PublicKeyPEM is the upstream key: this build would accept upstream releases as updates")
	}
	if updatesig.PublicKeyPEM == "" {
		return
	}
	if _, err := updatesig.ParsePublicKey(updatesig.PublicKeyPEM); err != nil {
		t.Fatalf("updater public key does not parse: %v", err)
	}
}

// TestCheckForUpdate_RefusesUpstreamSignedManifest serves SocialGouv's real
// signed v4.6.0 manifest and requires that this build does not offer it.
func TestCheckForUpdate_RefusesUpstreamSignedManifest(t *testing.T) {
	dir := filepath.Join("testdata", "upstream-v4.6.0")
	manifestBytes, err := os.ReadFile(filepath.Join(dir, "iterion-desktop-manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	sigBytes, err := os.ReadFile(filepath.Join(dir, "iterion-desktop-manifest.json.sig"))
	if err != nil {
		t.Fatal(err)
	}

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if strings.HasSuffix(r.URL.Path, ".sig") {
			w.Write(sigBytes)
			return
		}
		w.Write(manifestBytes)
	}))
	defer srv.Close()
	t.Setenv("ITERION_UPDATE_MANIFEST_URL", srv.URL+"/iterion-desktop-manifest.json")

	u := NewUpdater(NewConfig())
	u.client.Timeout = 2 * time.Second

	rel, err := u.CheckForUpdate(context.Background(), ChannelStable)
	if rel != nil {
		t.Fatalf("CheckForUpdate offered an upstream-signed release %+v", rel)
	}
	if err == nil {
		t.Fatal("CheckForUpdate returned no error for an upstream-signed manifest, want a refusal")
	}
	if updatesig.PublicKeyPEM == "" && hits.Load() != 0 {
		t.Fatalf("no key is configured but the updater made %d request(s)", hits.Load())
	}
}

// TestDownloadAndApply_NoKeyFetchesNothing ensures an updater without a key
// refuses before downloading.
func TestDownloadAndApply_NoKeyFetchesNothing(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.Write([]byte("artefact"))
	}))
	defer srv.Close()

	u := NewUpdater(NewConfig())
	u.pubkey = nil
	u.client.Timeout = 2 * time.Second

	err := u.DownloadAndApply(context.Background(), &Release{URL: srv.URL + "/a", SHA256: "00"}, nil)
	if err == nil {
		t.Fatal("DownloadAndApply succeeded without a public key")
	}
	if hits.Load() != 0 {
		t.Fatalf("DownloadAndApply fetched the artefact %d time(s) without a public key", hits.Load())
	}
}

// TestCheckForUpdate_404IsNoUpdate ensures the auto-updater treats a 404
// on the manifest URL as "no release published yet" rather than a hard
// error. The desktop UI's "Check for updates" button calls this directly
// and would otherwise surface a confusing "404 Not Found" string to users
// who simply haven't shipped a desktop release on their fork.
func TestCheckForUpdate_404IsNoUpdate(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "Not Found", http.StatusNotFound)
	}))
	defer srv.Close()

	t.Setenv("ITERION_UPDATE_MANIFEST_URL", srv.URL+"/manifest.json")

	cfg := NewConfig()
	u := NewUpdater(cfg)
	// A build without an embedded key refuses before the network; inject one
	// so the 404 path stays covered.
	priv, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	u.pubkey = &priv.PublicKey
	u.client.Timeout = 2 * time.Second

	rel, err := u.CheckForUpdate(context.Background(), ChannelStable)
	if err != nil {
		t.Fatalf("CheckForUpdate returned error %v on 404, want nil (no update available)", err)
	}
	if rel != nil {
		t.Fatalf("CheckForUpdate returned %+v on 404, want nil", rel)
	}
}
