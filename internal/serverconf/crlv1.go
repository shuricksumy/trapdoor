package serverconf

import (
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"errors"
	"time"
)

// Version 1 CRLs (no version field, no extensions) are what "openssl ca
// -gencrl" writes without a crlnumber file. OpenVPN takes them; Go's
// x509.ParseRevocationList does not, so their header is read here.

type crlV1 struct {
	TBS       asn1.RawValue
	Algorithm pkix.AlgorithmIdentifier
	Signature asn1.BitString
}

type tbsV1 struct {
	Raw        asn1.RawContent
	Version    int `asn1:"optional,default:0"`
	Algorithm  pkix.AlgorithmIdentifier
	Issuer     asn1.RawValue
	ThisUpdate time.Time
	NextUpdate time.Time     `asn1:"optional"`
	Rest       asn1.RawValue `asn1:"optional"` // revoked certificates
	Extensions asn1.RawValue `asn1:"optional,explicit,tag:0"`
}

// Signature algorithms by OID, for checking whose CRL it is.
var sigAlgorithms = map[string]x509.SignatureAlgorithm{
	"1.2.840.113549.1.1.5":  x509.SHA1WithRSA,
	"1.2.840.113549.1.1.11": x509.SHA256WithRSA,
	"1.2.840.113549.1.1.12": x509.SHA384WithRSA,
	"1.2.840.113549.1.1.13": x509.SHA512WithRSA,
	"1.2.840.10045.4.3.2":   x509.ECDSAWithSHA256,
	"1.2.840.10045.4.3.3":   x509.ECDSAWithSHA384,
	"1.2.840.10045.4.3.4":   x509.ECDSAWithSHA512,
	"1.3.101.112":           x509.PureEd25519,
}

func parseCRLV1(der []byte) (*x509.RevocationList, error) {
	var c crlV1
	if rest, err := asn1.Unmarshal(der, &c); err != nil || len(rest) > 0 {
		return nil, errors.New("not a CRL")
	}
	var t tbsV1
	if _, err := asn1.Unmarshal(c.TBS.FullBytes, &t); err != nil || t.Version != 0 {
		return nil, errors.New("not a CRL")
	}
	var rdn pkix.RDNSequence
	if _, err := asn1.Unmarshal(t.Issuer.FullBytes, &rdn); err != nil {
		return nil, errors.New("not a CRL")
	}
	l := &x509.RevocationList{
		Raw:                  der,
		RawTBSRevocationList: c.TBS.FullBytes,
		RawIssuer:            t.Issuer.FullBytes,
		Signature:            c.Signature.RightAlign(),
		SignatureAlgorithm:   sigAlgorithms[c.Algorithm.Algorithm.String()],
		ThisUpdate:           t.ThisUpdate,
		NextUpdate:           t.NextUpdate,
	}
	l.Issuer.FillFromRDNSequence(&rdn)
	return l, nil
}

// parseCRL reads a DER CRL of version 2 (Go) or 1 (here).
func parseCRL(der []byte) (*x509.RevocationList, error) {
	l, err := x509.ParseRevocationList(der)
	if err == nil {
		return l, nil
	}
	if v1, err1 := parseCRLV1(der); err1 == nil {
		return v1, nil
	}
	return nil, err
}
