package macos

import (
	"bytes"
	"crypto"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strings"
)

const (
	receiptLeafCN     = "Mac App Store and iTunes Store Receipt Signing"
	receiptType       = 0
	receiptAdamID     = 1
	receiptBundleID   = 2
	receiptAppVersion = 3
)

var (
	oidSignedData        = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 7, 2}
	oidData              = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 7, 1}
	oidSHA256            = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 2, 1}
	oidSHA1              = asn1.ObjectIdentifier{1, 3, 14, 3, 2, 26}
	oidRSAEncryption     = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 1, 1}
	oidSHA1WithRSA       = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 1, 5}
	oidSHA256WithRSA     = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 1, 11}
	oidReceiptSigning    = asn1.ObjectIdentifier{1, 2, 840, 113635, 100, 6, 11, 1}
	oidWWDRIntermediate  = asn1.ObjectIdentifier{1, 2, 840, 113635, 100, 6, 2, 1}
	receiptRootSHA256    = appleRootCAFingerprint
	receiptIntermediates = []string{
		"CE057691D730F89CA25E916F7335F4C8A15713DCD273A658C024023F8EB809C2",
		"53FD008278E5A595FE1E908AE9C5E5675F26243264A5A6438C023E3CE2870760",
	}
	errReceiptMalformed  = errors.New("the receipt is not a PKCS#7 signed message")
	errReceiptUnexpected = errors.New("the receipt has an unexpected structure")
)

func asn1Elements(b []byte) ([]asn1.RawValue, error) {
	var out []asn1.RawValue
	for len(b) > 0 {
		var rv asn1.RawValue
		rest, err := asn1.Unmarshal(b, &rv)
		if err != nil {
			return nil, err
		}
		out = append(out, rv)
		b = rest
	}
	return out, nil
}

func asn1Single(b []byte) (asn1.RawValue, error) {
	var rv asn1.RawValue
	rest, err := asn1.Unmarshal(b, &rv)
	if err != nil {
		return rv, err
	}
	if len(rest) != 0 {
		return rv, errors.New("trailing data")
	}
	return rv, nil
}

func isUniversal(rv asn1.RawValue, tag int, compound bool) bool {
	return rv.Class == asn1.ClassUniversal && rv.Tag == tag && rv.IsCompound == compound
}

func isContext(rv asn1.RawValue, tag int) bool {
	return rv.Class == asn1.ClassContextSpecific && rv.Tag == tag && rv.IsCompound
}

func parseOID(rv asn1.RawValue) (asn1.ObjectIdentifier, error) {
	var oid asn1.ObjectIdentifier
	_, err := asn1.Unmarshal(rv.FullBytes, &oid)
	return oid, err
}

func parseAlgorithm(rv asn1.RawValue) (asn1.ObjectIdentifier, error) {
	var alg pkix.AlgorithmIdentifier
	if _, err := asn1.Unmarshal(rv.FullBytes, &alg); err != nil {
		return nil, err
	}
	return alg.Algorithm, nil
}

type signedReceipt struct {
	content      []byte
	certs        []*x509.Certificate
	issuer       []byte
	serial       *big.Int
	digest       asn1.ObjectIdentifier
	sigAlgorithm asn1.ObjectIdentifier
	signature    []byte
}

func parseSignedReceipt(der []byte) (signedReceipt, error) {
	var r signedReceipt
	top, err := asn1Single(der)
	if err != nil || !isUniversal(top, asn1.TagSequence, true) {
		return r, errReceiptMalformed
	}
	ci, err := asn1Elements(top.Bytes)
	if err != nil || len(ci) != 2 || !isContext(ci[1], 0) {
		return r, errReceiptMalformed
	}
	if oid, err := parseOID(ci[0]); err != nil || !oid.Equal(oidSignedData) {
		return r, errReceiptMalformed
	}
	sdSeq, err := asn1Single(ci[1].Bytes)
	if err != nil || !isUniversal(sdSeq, asn1.TagSequence, true) {
		return r, errReceiptMalformed
	}
	sd, err := asn1Elements(sdSeq.Bytes)
	if err != nil || len(sd) < 4 {
		return r, errReceiptMalformed
	}
	encap, err := asn1Elements(sd[2].Bytes)
	if err != nil || !isUniversal(sd[2], asn1.TagSequence, true) || len(encap) != 2 || !isContext(encap[1], 0) {
		return r, errReceiptUnexpected
	}
	if oid, err := parseOID(encap[0]); err != nil || !oid.Equal(oidData) {
		return r, errReceiptUnexpected
	}
	octets, err := asn1Single(encap[1].Bytes)
	if err != nil || !isUniversal(octets, asn1.TagOctetString, false) {
		return r, errReceiptUnexpected
	}
	r.content = octets.Bytes
	rest := sd[3:]
	if len(rest) > 0 && isContext(rest[0], 0) {
		if r.certs, err = x509.ParseCertificates(rest[0].Bytes); err != nil {
			return r, fmt.Errorf("the receipt's certificates do not parse: %w", err)
		}
		rest = rest[1:]
	}
	if len(rest) > 0 && isContext(rest[0], 1) {
		rest = rest[1:]
	}
	if len(rest) != 1 || !isUniversal(rest[0], asn1.TagSet, true) {
		return r, errReceiptUnexpected
	}
	signers, err := asn1Elements(rest[0].Bytes)
	if err != nil || len(signers) != 1 {
		return r, errors.New("the receipt does not have exactly one signer")
	}
	si, err := asn1Elements(signers[0].Bytes)
	if err != nil || len(si) < 5 {
		return r, errReceiptUnexpected
	}
	var ias struct {
		Issuer asn1.RawValue
		Serial *big.Int
	}
	if _, err := asn1.Unmarshal(si[1].FullBytes, &ias); err != nil {
		return r, errReceiptUnexpected
	}
	r.issuer, r.serial = ias.Issuer.FullBytes, ias.Serial
	if r.digest, err = parseAlgorithm(si[2]); err != nil {
		return r, errReceiptUnexpected
	}
	if isContext(si[3], 0) {
		return r, errors.New("the receipt has signed attributes, which the agent does not accept")
	}
	if r.sigAlgorithm, err = parseAlgorithm(si[3]); err != nil {
		return r, errReceiptUnexpected
	}
	if !isUniversal(si[4], asn1.TagOctetString, false) {
		return r, errReceiptUnexpected
	}
	r.signature = si[4].Bytes
	return r, nil
}

func hasExtension(c *x509.Certificate, oid asn1.ObjectIdentifier) bool {
	for _, e := range c.Extensions {
		if e.Id.Equal(oid) {
			return true
		}
	}
	return false
}

func certSHA256(c *x509.Certificate) string {
	sum := sha256.Sum256(c.Raw)
	return hex.EncodeToString(sum[:])
}

// Apple still signs receipts with SHA-1 under expired certificates; the codesign
// requirement on the staged app, not the receipt, authorises the app bytes.
func rsaDigest(h crypto.Hash, data []byte) []byte {
	if h == crypto.SHA1 {
		sum := sha1.Sum(data)
		return sum[:]
	}
	sum := sha256.Sum256(data)
	return sum[:]
}

func verifyRSA(pub any, h crypto.Hash, data, sig []byte) error {
	key, ok := pub.(*rsa.PublicKey)
	if !ok {
		return errors.New("not an RSA key")
	}
	return rsa.VerifyPKCS1v15(key, h, rsaDigest(h, data), sig)
}

func checkCertSignedBy(child, parent *x509.Certificate) error {
	var h crypto.Hash
	switch child.SignatureAlgorithm {
	case x509.SHA1WithRSA:
		h = crypto.SHA1
	case x509.SHA256WithRSA:
		h = crypto.SHA256
	default:
		return fmt.Errorf("unsupported certificate signature %v", child.SignatureAlgorithm)
	}
	if !bytes.Equal(child.RawIssuer, parent.RawSubject) || !parent.IsCA {
		return errors.New("issuer mismatch")
	}
	return verifyRSA(parent.PublicKey, h, child.RawTBSCertificate, child.Signature)
}

func verifyReceiptSignature(der []byte) ([]byte, error) {
	r, err := parseSignedReceipt(der)
	if err != nil {
		return nil, err
	}
	var h crypto.Hash
	switch {
	case r.digest.Equal(oidSHA256) && (r.sigAlgorithm.Equal(oidRSAEncryption) || r.sigAlgorithm.Equal(oidSHA256WithRSA)):
		h = crypto.SHA256
	case r.digest.Equal(oidSHA1) && (r.sigAlgorithm.Equal(oidRSAEncryption) || r.sigAlgorithm.Equal(oidSHA1WithRSA)):
		h = crypto.SHA1
	default:
		return nil, errors.New("the receipt is not signed with RSA and SHA-1 or SHA-256")
	}
	var leaf, inter, root *x509.Certificate
	for _, c := range r.certs {
		fp := certSHA256(c)
		switch {
		case strings.EqualFold(fp, receiptRootSHA256):
			root = c
		case slices.ContainsFunc(receiptIntermediates, func(p string) bool { return strings.EqualFold(p, fp) }):
			inter = c
		case bytes.Equal(c.RawIssuer, r.issuer) && c.SerialNumber.Cmp(r.serial) == 0:
			leaf = c
		}
	}
	switch {
	case leaf == nil:
		return nil, errors.New("the receipt does not carry its signing certificate")
	case root == nil:
		return nil, errors.New("the receipt's chain does not include Apple Root CA")
	case inter == nil || !hasExtension(inter, oidWWDRIntermediate):
		return nil, errors.New("the receipt is not signed through Apple's developer relations CA")
	case leaf.Subject.CommonName != receiptLeafCN || len(leaf.Subject.Organization) != 1 || leaf.Subject.Organization[0] != "Apple Inc." || !hasExtension(leaf, oidReceiptSigning) || leaf.IsCA:
		return nil, errors.New("the receipt is not signed by Apple's Mac App Store receipt certificate")
	}
	if err := checkCertSignedBy(leaf, inter); err != nil {
		return nil, fmt.Errorf("the receipt's certificate chain does not verify: %w", err)
	}
	if err := checkCertSignedBy(inter, root); err != nil {
		return nil, fmt.Errorf("the receipt's certificate chain does not verify: %w", err)
	}
	if err := verifyRSA(leaf.PublicKey, h, r.content, r.signature); err != nil {
		return nil, errors.New("the receipt's signature does not match its content")
	}
	return r.content, nil
}

type receiptAttribute struct {
	Type    int
	Version int
	Value   []byte
}

func receiptFields(payload []byte) (map[int]string, error) {
	set, err := asn1Single(payload)
	if err != nil || !isUniversal(set, asn1.TagSet, true) {
		return nil, errors.New("the receipt payload is not a set of attributes")
	}
	items, err := asn1Elements(set.Bytes)
	if err != nil {
		return nil, errors.New("the receipt payload does not parse")
	}
	out := map[int]string{}
	for _, it := range items {
		var a receiptAttribute
		if rest, err := asn1.Unmarshal(it.FullBytes, &a); err != nil || len(rest) != 0 {
			return nil, errors.New("a receipt attribute does not parse")
		}
		if a.Type < receiptType || a.Type > receiptAppVersion {
			continue
		}
		if _, dup := out[a.Type]; dup {
			return nil, fmt.Errorf("the receipt has attribute %d more than once", a.Type)
		}
		v, err := asn1Single(a.Value)
		if err != nil {
			return nil, fmt.Errorf("receipt attribute %d does not parse", a.Type)
		}
		if a.Type == receiptAdamID {
			var n *big.Int
			if !isUniversal(v, asn1.TagInteger, false) {
				return nil, fmt.Errorf("receipt attribute %d is not an integer", a.Type)
			}
			if _, err := asn1.Unmarshal(v.FullBytes, &n); err != nil || n.Sign() <= 0 {
				return nil, fmt.Errorf("receipt attribute %d is not a positive integer", a.Type)
			}
			out[a.Type] = n.String()
			continue
		}
		if !isUniversal(v, asn1.TagUTF8String, false) {
			return nil, fmt.Errorf("receipt attribute %d is not a UTF-8 string", a.Type)
		}
		out[a.Type] = string(v.Bytes)
	}
	return out, nil
}

// Type 3 is CFBundleShortVersionString on macOS (4.53.287 in a real Slack receipt), not CFBundleVersion.
func verifyAppStoreReceipt(der []byte, adamID, bundleID, version string) error {
	payload, err := verifyReceiptSignature(der)
	if err != nil {
		return verifyFailed("%v", err)
	}
	f, err := receiptFields(payload)
	if err != nil {
		return verifyFailed("%v", err)
	}
	switch {
	case f[receiptType] != "Production" && f[receiptType] != "ProductionStub":
		return verifyFailed("the receipt type is %q, not Production", f[receiptType])
	case f[receiptAdamID] != adamID:
		return verifyFailed("the receipt is for App Store ID %q, not %s", f[receiptAdamID], adamID)
	case f[receiptBundleID] != bundleID || f[receiptAppVersion] != version:
		return verifyFailed("the receipt is for %q %q, not %s %s", f[receiptBundleID], f[receiptAppVersion], bundleID, version)
	}
	return nil
}
