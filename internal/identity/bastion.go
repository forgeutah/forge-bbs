package identity

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	gossh "golang.org/x/crypto/ssh"
)

// This file is for running behind forge-proxy's SSH bastion. There the
// member's own key never reaches forge-bbs. The bastion checks it, then
// opens its own connection here with a short-lived certificate signed by
// its CA. The certificate carries the fingerprint of the key the member
// signed in to the bastion with, and that fingerprint is looked up the same
// way a directly connected key would be. So forge-bbs trusts exactly one
// thing: a certificate that CA signed.

// CertFingerprintExt is the certificate extension forge-proxy puts the
// SHA256 fingerprint of the member's own key in. It is forge-proxy's
// sshca.FingerprintExtension.
const CertFingerprintExt = "forge-fingerprint@forgeut.dev"

// ErrNotBastion means a connection did not present a certificate signed by
// forge-proxy's CA: it did not come through the bastion.
var ErrNotBastion = errors.New("identity: not a certificate from forge-proxy's SSH CA")

// Authority is the set of CA keys whose certificates are believed.
type Authority struct {
	keys [][]byte
}

// ParseAuthority reads one or more CA public keys in authorized_keys form
// ("ssh-ed25519 AAAA… comment"), separated by commas or new lines. More
// than one lets the CA be rotated.
func ParseAuthority(s string) (*Authority, error) {
	a := &Authority{}
	for _, line := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == '\n' }) {
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		key, _, _, _, err := gossh.ParseAuthorizedKey([]byte(line))
		if err != nil {
			return nil, fmt.Errorf("identity: SSH CA key %q is not a public key: %w", line, err)
		}
		if _, isCert := key.(*gossh.Certificate); isCert {
			return nil, errors.New("identity: the SSH CA must be a plain public key, not a certificate")
		}
		a.keys = append(a.keys, key.Marshal())
	}
	if len(a.keys) == 0 {
		return nil, errors.New("identity: no SSH CA key given")
	}
	return a, nil
}

// Check returns the certificate behind key when it is one the bastion
// issued for this SSH user: a user certificate, signed by a trusted CA,
// inside its validity window, naming user as its one principal. Anything
// else is ErrNotBastion.
func (a *Authority) Check(user string, key gossh.PublicKey) (*gossh.Certificate, error) {
	cert, ok := key.(*gossh.Certificate)
	if !ok || cert.CertType != gossh.UserCert || cert.SignatureKey == nil {
		return nil, ErrNotBastion
	}
	trusted := false
	for _, ca := range a.keys {
		trusted = trusted || bytes.Equal(ca, cert.SignatureKey.Marshal())
	}
	// A certificate with no principals is valid for every user under SSH's
	// rules. The bastion always names one, so anything else is refused.
	if !trusted || user == "" || len(cert.ValidPrincipals) != 1 {
		return nil, ErrNotBastion
	}
	// CheckCert verifies the signature, the validity window, that user is
	// the principal, and that no critical option is one we do not honour.
	if err := (&gossh.CertChecker{}).CheckCert(user, cert); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNotBastion, err)
	}
	return cert, nil
}

// Fingerprint reads the member's key fingerprint out of a certificate that
// Check has accepted. Never call it with one that has not been through
// Check: the contents of an unverified certificate are whatever its sender
// wrote.
func Fingerprint(cert *gossh.Certificate) (string, error) {
	fp, ok := cert.Extensions[CertFingerprintExt]
	if !ok {
		return "", fmt.Errorf("identity: the certificate has no %s extension: forge-proxy needs upgrading to send it", CertFingerprintExt)
	}
	// SHA256:<43 characters of unpadded base64>.
	b64, found := strings.CutPrefix(fp, "SHA256:")
	if raw, err := base64.RawStdEncoding.DecodeString(b64); !found || err != nil || len(raw) != 32 {
		return "", fmt.Errorf("identity: the certificate's %s extension is not a SHA256 fingerprint", CertFingerprintExt)
	}
	return fp, nil
}
