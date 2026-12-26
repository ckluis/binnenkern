package binnenkern

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"os"
	"time"
)

// secureTo is how the server talks to a mail server or a mailbox. Authority is
// a file with the certificate of a company that signs its own. It counts
// beside those the computer trusts, and the name and the days are checked all
// the same.
func secureTo(host, authority string) (*tls.Config, error) {
	out := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
	if authority == "" {
		return out, nil
	}
	raw, e := os.ReadFile(authority)
	if e != nil {
		return nil, fmt.Errorf("The certificate in the mail settings cannot be read.")
	}
	pool, e := x509.SystemCertPool()
	if e != nil {
		pool = x509.NewCertPool()
	}
	if !pool.AppendCertsFromPEM(raw) {
		return nil, fmt.Errorf("The certificate in the mail settings cannot be read.")
	}
	out.RootCAs = pool
	return out, nil
}

// notSecure says why a connection is not secure. Nothing is said about other
// troubles.
func notSecure(host string, e error) error {
	name, days, unknown := x509.HostnameError{}, x509.CertificateInvalidError{}, x509.UnknownAuthorityError{}
	wrong, plain := (*tls.CertificateVerificationError)(nil), tls.RecordHeaderError{}
	switch {
	case errors.As(e, &name):
		return fmt.Errorf("The certificate of %s belongs to another server, so nobody signed in there.", host)
	case errors.As(e, &days) && days.Reason == x509.Expired:
		if days.Cert != nil && time.Now().Before(days.Cert.NotBefore) {
			return fmt.Errorf("The certificate of %s is not valid yet, so nobody signed in there.", host)
		}
		return fmt.Errorf("The certificate of %s has expired, so nobody signed in there.", host)
	case errors.As(e, &unknown):
		return fmt.Errorf("The certificate of %s is not from an authority that this server trusts, so nobody signed in there.", host)
	case errors.As(e, &wrong):
		return fmt.Errorf("The certificate of %s is not valid, so nobody signed in there.", host)
	case errors.As(e, &plain):
		return fmt.Errorf("%s does not answer with a secure connection, so nobody signed in there.", host)
	}
	return nil
}
