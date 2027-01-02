package macos

import (
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"math/big"
	"strings"
	"sync"
	"testing"
	"time"
)

type receiptPKI struct {
	root, inter, leaf *x509.Certificate
	leafKey           *rsa.PrivateKey
}

type pkiOptions struct {
	leafCN        string
	noLeafMarker  bool
	noInterMarker bool
	expired       bool
	sha1          bool
}

var (
	testKeysOnce sync.Once
	testKeys     [3]*rsa.PrivateKey
)

func receiptTestKeys(t *testing.T) [3]*rsa.PrivateKey {
	t.Helper()
	testKeysOnce.Do(func() {
		for i := range testKeys {
			k, err := rsa.GenerateKey(rand.Reader, 2048)
			if err != nil {
				panic(err)
			}
			testKeys[i] = k
		}
	})
	return testKeys
}

func newReceiptPKI(t *testing.T, o pkiOptions) receiptPKI {
	t.Helper()
	keys := receiptTestKeys(t)
	now := time.Now()
	notAfter := now.Add(24 * time.Hour)
	if o.expired {
		now, notAfter = now.Add(-10*24*time.Hour), now.Add(-24*time.Hour)
	}
	alg := x509.SHA256WithRSA
	if o.sha1 {
		alg = x509.SHA1WithRSA
	}
	marker := func(oid asn1.ObjectIdentifier, skip bool) []pkix.Extension {
		if skip {
			return nil
		}
		return []pkix.Extension{{Id: oid, Value: []byte{5, 0}}}
	}
	make1 := func(tmpl, parent *x509.Certificate, pub *rsa.PublicKey, signer *rsa.PrivateKey) *x509.Certificate {
		der, err := x509.CreateCertificate(rand.Reader, tmpl, parent, pub, signer)
		if err != nil {
			t.Fatal(err)
		}
		c, err := x509.ParseCertificate(der)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	rootTmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Test Root CA", Organization: []string{"Apple Inc."}},
		NotBefore: now.Add(-time.Hour), NotAfter: notAfter, IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign, SignatureAlgorithm: alg}
	root := make1(rootTmpl, rootTmpl, &keys[0].PublicKey, keys[0])
	interTmpl := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "Test WWDR", Organization: []string{"Apple Inc."}},
		NotBefore: now.Add(-time.Hour), NotAfter: notAfter, IsCA: true, BasicConstraintsValid: true, MaxPathLenZero: true, SignatureAlgorithm: alg,
		KeyUsage: x509.KeyUsageCertSign, ExtraExtensions: marker(oidWWDRIntermediate, o.noInterMarker)}
	inter := make1(interTmpl, root, &keys[1].PublicKey, keys[0])
	cn := o.leafCN
	if cn == "" {
		cn = receiptLeafCN
	}
	leafTmpl := &x509.Certificate{SerialNumber: big.NewInt(3), Subject: pkix.Name{CommonName: cn, Organization: []string{"Apple Inc."}},
		NotBefore: now.Add(-time.Hour), NotAfter: notAfter, BasicConstraintsValid: true, SignatureAlgorithm: alg,
		KeyUsage: x509.KeyUsageDigitalSignature, ExtraExtensions: marker(oidReceiptSigning, o.noLeafMarker)}
	leaf := make1(leafTmpl, inter, &keys[2].PublicKey, keys[1])
	return receiptPKI{root: root, inter: inter, leaf: leaf, leafKey: keys[2]}
}

func trustPKI(t *testing.T, pki receiptPKI) {
	t.Helper()
	oldRoot, oldInter := receiptRootSHA256, receiptIntermediates
	t.Cleanup(func() { receiptRootSHA256, receiptIntermediates = oldRoot, oldInter })
	receiptRootSHA256 = certSHA256(pki.root)
	receiptIntermediates = []string{certSHA256(pki.inter)}
}

func tlv(class, tag int, compound bool, content ...[]byte) []byte {
	b, err := asn1.Marshal(asn1.RawValue{Class: class, Tag: tag, IsCompound: compound, Bytes: bytes.Join(content, nil)})
	if err != nil {
		panic(err)
	}
	return b
}

func mustMarshal(v any, params string) []byte {
	b, err := asn1.MarshalWithParams(v, params)
	if err != nil {
		panic(err)
	}
	return b
}

func seq(c ...[]byte) []byte { return tlv(asn1.ClassUniversal, asn1.TagSequence, true, c...) }
func set(c ...[]byte) []byte { return tlv(asn1.ClassUniversal, asn1.TagSet, true, c...) }
func algID(oid asn1.ObjectIdentifier) []byte {
	return mustMarshal(pkix.AlgorithmIdentifier{Algorithm: oid, Parameters: asn1.NullRawValue}, "")
}

func receiptPayload(attrs ...receiptAttribute) []byte {
	return mustMarshal(attrs, "set")
}

func utf8Attr(typ int, v string) receiptAttribute {
	return receiptAttribute{Type: typ, Version: 1, Value: mustMarshal(v, "utf8")}
}

type receiptBuild struct {
	payload    []byte
	signedOver []byte
	digest     asn1.ObjectIdentifier
	signedAttr bool
	signers    int
	certs      []*x509.Certificate
}

func buildReceipt(t *testing.T, pki receiptPKI, b receiptBuild) []byte {
	t.Helper()
	if b.signedOver == nil {
		b.signedOver = b.payload
	}
	if b.digest == nil {
		b.digest = oidSHA256
	}
	if b.signers == 0 {
		b.signers = 1
	}
	if b.certs == nil {
		b.certs = []*x509.Certificate{pki.leaf, pki.inter, pki.root}
	}
	h := crypto.SHA256
	if b.digest.Equal(oidSHA1) {
		h = crypto.SHA1
	}
	sig, err := rsa.SignPKCS1v15(rand.Reader, pki.leafKey, h, rsaDigest(h, b.signedOver))
	if err != nil {
		t.Fatal(err)
	}
	ias := seq(pki.leaf.RawIssuer, mustMarshal(pki.leaf.SerialNumber, ""))
	parts := [][]byte{mustMarshal(1, ""), ias, algID(b.digest)}
	if b.signedAttr {
		parts = append(parts, tlv(asn1.ClassContextSpecific, 0, true, seq(mustMarshal(oidData, ""))))
	}
	parts = append(parts, algID(oidRSAEncryption), tlv(asn1.ClassUniversal, asn1.TagOctetString, false, sig))
	si := seq(parts...)
	var signers [][]byte
	for i := 0; i < b.signers; i++ {
		signers = append(signers, si)
	}
	var raws [][]byte
	for _, c := range b.certs {
		raws = append(raws, c.Raw)
	}
	encap := seq(mustMarshal(oidData, ""), tlv(asn1.ClassContextSpecific, 0, true, tlv(asn1.ClassUniversal, asn1.TagOctetString, false, b.payload)))
	sd := seq(mustMarshal(1, ""), set(algID(b.digest)), encap, tlv(asn1.ClassContextSpecific, 0, true, raws...), set(signers...))
	return seq(mustMarshal(oidSignedData, ""), tlv(asn1.ClassContextSpecific, 0, true, sd))
}

func slackPayload() []byte {
	return receiptPayload(utf8Attr(0, "Production"), utf8Attr(2, "com.tinyspeck.slackmacgap"), utf8Attr(3, "4.53.287"), utf8Attr(19, "4.51.180"),
		receiptAttribute{Type: 1, Version: 1, Value: mustMarshal(803453959, "")})
}

const slackAdamID = "803453959"

func TestVerifyAppStoreReceipt(t *testing.T) {
	for label, o := range map[string]pkiOptions{
		"sha256":           {},
		"sha1 like iMovie": {sha1: true, expired: true},
		"expired":          {expired: true},
	} {
		pki := newReceiptPKI(t, o)
		trustPKI(t, pki)
		b := receiptBuild{payload: slackPayload()}
		if o.sha1 {
			b.digest = oidSHA1
		}
		good := buildReceipt(t, pki, b)
		if err := verifyAppStoreReceipt(good, slackAdamID, "com.tinyspeck.slackmacgap", "4.53.287"); err != nil {
			t.Fatalf("%s: valid receipt refused: %v", label, err)
		}
		for name, c := range map[string]struct{ adam, id, version, want string }{
			"original version": {slackAdamID, "com.tinyspeck.slackmacgap", "4.51.180", "the receipt is for"},
			"other app":        {slackAdamID, "com.other", "4.53.287", "the receipt is for"},
			"prefix":           {slackAdamID, "com.tinyspeck.slack", "4.53.287", "the receipt is for"},
			"version prefix":   {slackAdamID, "com.tinyspeck.slackmacgap", "4.53.28", "the receipt is for"},
			"other adam id":    {"803453958", "com.tinyspeck.slackmacgap", "4.53.287", "App Store ID"},
		} {
			wantVerifyFailure(t, label+" "+name, verifyAppStoreReceipt(good, c.adam, c.id, c.version), c.want)
		}
	}
}

func TestVerifyAppStoreReceiptAcceptsStubType(t *testing.T) {
	pki := newReceiptPKI(t, pkiOptions{})
	trustPKI(t, pki)
	adam := receiptAttribute{Type: 1, Version: 1, Value: mustMarshal(803453959, "")}
	payload := receiptPayload(utf8Attr(0, "ProductionStub"), adam, utf8Attr(2, "com.tinyspeck.slackmacgap"), utf8Attr(3, "4.53.287"))
	if err := verifyAppStoreReceipt(buildReceipt(t, pki, receiptBuild{payload: payload}), slackAdamID, "com.tinyspeck.slackmacgap", "4.53.287"); err != nil {
		t.Fatalf("ProductionStub receipt refused: %v", err)
	}
}

func TestVerifyAppStoreReceiptRefusals(t *testing.T) {
	pki := newReceiptPKI(t, pkiOptions{})
	payload := slackPayload()
	other := newReceiptPKI(t, pkiOptions{leafCN: "Developer ID Application: Someone"})
	noLeafMarker := newReceiptPKI(t, pkiOptions{noLeafMarker: true})
	noInterMarker := newReceiptPKI(t, pkiOptions{noInterMarker: true})
	unpinnedInter := receiptPKI{root: noInterMarker.root, inter: pki.inter}
	good := buildReceipt(t, pki, receiptBuild{payload: payload})
	attrs := func(a ...receiptAttribute) []byte { return receiptPayload(a...) }
	base := []receiptAttribute{utf8Attr(0, "Production"), {Type: 1, Version: 1, Value: mustMarshal(803453959, "")}}
	with := func(extra ...receiptAttribute) []byte {
		return attrs(append(append([]receiptAttribute{}, base...), extra...)...)
	}
	cases := map[string]struct {
		der  []byte
		want string
		pki  *receiptPKI
	}{
		"tampered content":  {buildReceipt(t, pki, receiptBuild{payload: payload, signedOver: append([]byte{0}, payload...)}), "signature does not match", nil},
		"flipped byte":      {flip(good, len(good)-300), "", nil},
		"other leaf":        {buildReceipt(t, other, receiptBuild{payload: payload}), "receipt certificate", &other},
		"no leaf marker":    {buildReceipt(t, noLeafMarker, receiptBuild{payload: payload}), "receipt certificate", &noLeafMarker},
		"no inter marker":   {buildReceipt(t, noInterMarker, receiptBuild{payload: payload}), "developer relations CA", &noInterMarker},
		"unpinned inter":    {buildReceipt(t, noInterMarker, receiptBuild{payload: payload}), "developer relations CA", &unpinnedInter},
		"no root":           {buildReceipt(t, pki, receiptBuild{payload: payload, certs: []*x509.Certificate{pki.leaf, pki.inter}}), "Apple Root CA", nil},
		"no inter":          {buildReceipt(t, pki, receiptBuild{payload: payload, certs: []*x509.Certificate{pki.leaf, pki.root}}), "developer relations CA", nil},
		"no leaf":           {buildReceipt(t, pki, receiptBuild{payload: payload, certs: []*x509.Certificate{pki.inter, pki.root}}), "signing certificate", nil},
		"md5":               {buildReceipt(t, pki, receiptBuild{payload: payload, digest: asn1.ObjectIdentifier{1, 2, 840, 113549, 2, 5}}), "SHA-1 or SHA-256", nil},
		"signed attributes": {buildReceipt(t, pki, receiptBuild{payload: payload, signedAttr: true}), "signed attributes", nil},
		"two signers":       {buildReceipt(t, pki, receiptBuild{payload: payload, signers: 2}), "exactly one signer", nil},
		"trailing data":     {append(append([]byte(nil), good...), 0), "PKCS#7", nil},
		"garbage":           {[]byte("not a receipt"), "PKCS#7", nil},
		"empty":             {nil, "PKCS#7", nil},
		"duplicate id":      {buildReceipt(t, pki, receiptBuild{payload: with(utf8Attr(2, "com.tinyspeck.slackmacgap"), utf8Attr(2, "com.other"), utf8Attr(3, "4.53.287"))}), "more than once", nil},
		"ia5 version":       {buildReceipt(t, pki, receiptBuild{payload: with(utf8Attr(2, "com.tinyspeck.slackmacgap"), receiptAttribute{Type: 3, Version: 1, Value: mustMarshal("4.53.287", "ia5")})}), "not a UTF-8 string", nil},
		"not a set":         {buildReceipt(t, pki, receiptBuild{payload: mustMarshal("com.tinyspeck.slackmacgap 4.53.287", "utf8")}), "set of attributes", nil},
		"missing version":   {buildReceipt(t, pki, receiptBuild{payload: with(utf8Attr(2, "com.tinyspeck.slackmacgap"))}), "the receipt is for", nil},
		"sandbox":           {buildReceipt(t, pki, receiptBuild{payload: attrs(utf8Attr(0, "ProductionSandbox"), base[1], utf8Attr(2, "com.tinyspeck.slackmacgap"), utf8Attr(3, "4.53.287"))}), "not Production", nil},
		"no type":           {buildReceipt(t, pki, receiptBuild{payload: attrs(base[1], utf8Attr(2, "com.tinyspeck.slackmacgap"), utf8Attr(3, "4.53.287"))}), "not Production", nil},
		"no adam id":        {buildReceipt(t, pki, receiptBuild{payload: attrs(base[0], utf8Attr(2, "com.tinyspeck.slackmacgap"), utf8Attr(3, "4.53.287"))}), "App Store ID", nil},
		"adam id as text":   {buildReceipt(t, pki, receiptBuild{payload: attrs(base[0], utf8Attr(1, "803453959"), utf8Attr(2, "com.tinyspeck.slackmacgap"), utf8Attr(3, "4.53.287"))}), "not an integer", nil},
	}
	for label, c := range cases {
		trust := pki
		if c.pki != nil {
			trust = *c.pki
		}
		trustPKI(t, trust)
		err := verifyAppStoreReceipt(c.der, slackAdamID, "com.tinyspeck.slackmacgap", "4.53.287")
		wantVerifyFailure(t, label, err, c.want)
	}
	trustPKI(t, pki)
	receiptRootSHA256 = strings.Repeat("00", 32)
	wantVerifyFailure(t, "unpinned root", verifyAppStoreReceipt(good, slackAdamID, "com.tinyspeck.slackmacgap", "4.53.287"), "Apple Root CA")
}

func TestReceiptPinsAreApples(t *testing.T) {
	if !strings.EqualFold(receiptRootSHA256, appleRootCAFingerprint) || !strings.HasPrefix(appleRootCAFingerprint, "B0B1730E") {
		t.Fatalf("receipt root pin %s", receiptRootSHA256)
	}
	if len(receiptIntermediates) != 2 || !strings.HasPrefix(receiptIntermediates[0], "CE057691") || !strings.HasPrefix(receiptIntermediates[1], "53FD0082") {
		t.Fatalf("intermediate pins %v", receiptIntermediates)
	}
}

func flip(b []byte, i int) []byte {
	out := append([]byte(nil), b...)
	out[i] ^= 0xff
	return out
}
