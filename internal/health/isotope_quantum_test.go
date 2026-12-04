package health

import (
	"crypto/ed25519"
	"crypto/mldsa"
	"crypto/rand"
	"encoding/base64"
	"testing"
	"time"

	"github.com/james-gibson/isotope"
)

// mlDSARoot makes a post-quantum root and returns the pinned form of its public
// half plus the private half the test uses to certify a cluster.
func mlDSARoot(t *testing.T) (string, *mldsa.PrivateKey) {
	t.Helper()
	priv, err := mldsa.GenerateKey(mldsa.MLDSA65())
	if err != nil {
		t.Fatalf("generate ml-dsa-65 root: %v", err)
	}
	return base64.StdEncoding.EncodeToString(priv.PublicKey().Bytes()), priv
}

// mlDSACertifiedCluster mints an ML-DSA-65 cluster key and the certificate a
// root issues for it. The alarm only ever holds the root's public key.
func mlDSACertifiedCluster(t *testing.T, issuer string, issuerKey *mldsa.PrivateKey) (isotope.Certificate, *mldsa.PrivateKey) {
	t.Helper()
	priv, err := mldsa.GenerateKey(mldsa.MLDSA65())
	if err != nil {
		t.Fatalf("generate ml-dsa-65 cluster key: %v", err)
	}
	cert, err := isotope.SignCertificateMLDSA65(isotope.Certificate{
		Cluster:   attCluster,
		PublicKey: base64.StdEncoding.EncodeToString(priv.PublicKey().Bytes()),
		Issuer:    issuer,
		Scope:     []string{isotope.ScopeAttest},
	}, issuerKey)
	if err != nil {
		t.Fatalf("sign ml-dsa-65 certificate: %v", err)
	}
	return cert, priv
}

// TestMLDSACertificateRegistrationReachesCertification is the post-quantum path
// end to end: an ML-DSA root is the only pin, the cluster signs an ML-DSA
// receipt, and the registry/mDNS evidence still decides the rung.
func TestMLDSACertificateRegistrationReachesCertification(t *testing.T) {
	endpoint := "http://127.0.0.1:64400/mcp"
	rootPub, rootPriv := mlDSARoot(t)
	cert, clusterKey := mlDSACertifiedCluster(t, isotope.PublicSeedCluster, rootPriv)

	_, srv, _ := attestedServer(t, nil,
		map[string]string{isotope.PublicSeedCluster: rootPub},
		isotope.Advertisement{Cluster: attCluster, Host: "127.0.0.1", Port: 19100})
	defer srv.Close()

	att, err := isotope.SignReceiptMLDSA65(clusterKey, cert, endpoint, time.Now())
	if err != nil {
		t.Fatalf("sign ml-dsa-65 receipt: %v", err)
	}
	view := registerIsotope(t, srv.URL, registrationBody(t, endpoint, &att))
	if view.TrustRung != 6 {
		t.Fatalf("trust rung = %d, want 6 for an ML-DSA certificate (evidence: %v)", view.TrustRung, view.Evidence)
	}
	if view.AttestedBy != attCluster {
		t.Fatalf("attested_by = %q, want %q", view.AttestedBy, attCluster)
	}
}

// TestMLDSAOnlyPinRefusesEd25519Receipt: pinning only ML-DSA roots is the
// quantum-safe configuration, so an Ed25519 receipt must stay at the floor even
// when its own Ed25519 root would have accepted it.
func TestMLDSAOnlyPinRefusesEd25519Receipt(t *testing.T) {
	endpoint := "http://127.0.0.1:64501/mcp"
	edPub, edPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate ed25519 root: %v", err)
	}
	cert, err := isotope.SignCertificate(isotope.Certificate{
		Cluster:   attCluster,
		PublicKey: base64.StdEncoding.EncodeToString(edPub),
		Issuer:    "home",
		Scope:     []string{isotope.ScopeAttest},
	}, edPriv)
	if err != nil {
		t.Fatalf("sign ed25519 certificate: %v", err)
	}
	att := isotope.SignReceiptEd25519(edPriv, cert, endpoint, time.Now())

	pqPub, _ := mlDSARoot(t)
	_, srv, _ := attestedServer(t, nil,
		map[string]string{"pq-home": pqPub},
		isotope.Advertisement{Cluster: attCluster, Host: "127.0.0.1", Port: 19100})
	defer srv.Close()

	view := registerIsotope(t, srv.URL, registrationBody(t, endpoint, &att))
	if view.TrustRung != 2 {
		t.Fatalf("trust rung = %d, want 2: an ML-DSA-only pin accepted an Ed25519 receipt (evidence: %v)",
			view.TrustRung, view.Evidence)
	}
}

// TestEd25519RootCertifiesAnMLDSACluster covers the migration shape: the issuer
// is still classical, but the cluster key and receipt are post-quantum. A
// verifier that pins the Ed25519 root checks the ML-DSA receipt it carries.
func TestEd25519RootCertifiesAnMLDSACluster(t *testing.T) {
	endpoint := "http://127.0.0.1:64400/mcp"
	rootPub, rootPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate root: %v", err)
	}
	clusterKey, err := mldsa.GenerateKey(mldsa.MLDSA65())
	if err != nil {
		t.Fatalf("generate cluster key: %v", err)
	}
	cert, err := isotope.SignCertificate(isotope.Certificate{
		Cluster:   attCluster,
		PublicKey: base64.StdEncoding.EncodeToString(clusterKey.PublicKey().Bytes()),
		Issuer:    isotope.PublicSeedCluster,
		Scope:     []string{isotope.ScopeAttest},
	}, rootPriv)
	if err != nil {
		t.Fatalf("sign certificate: %v", err)
	}
	att, err := isotope.SignReceiptMLDSA65(clusterKey, cert, endpoint, time.Now())
	if err != nil {
		t.Fatalf("sign ml-dsa-65 receipt: %v", err)
	}

	_, srv, _ := attestedServer(t, nil,
		map[string]string{isotope.PublicSeedCluster: b64(rootPub)},
		isotope.Advertisement{Cluster: attCluster, Host: "127.0.0.1", Port: 19100})
	defer srv.Close()

	view := registerIsotope(t, srv.URL, registrationBody(t, endpoint, &att))
	if view.TrustRung != 6 {
		t.Fatalf("trust rung = %d, want 6 for an Ed25519-rooted ML-DSA receipt (evidence: %v)",
			view.TrustRung, view.Evidence)
	}
}
