package engine

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func Key(code string) []byte {
	v := sha256.Sum256([]byte("LanProjectSync-v1:" + strings.TrimSpace(code)))
	return v[:]
}

func Digest(body []byte) string { v := sha256.Sum256(body); return hex.EncodeToString(v[:]) }

func MAC(key []byte, text string) string {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(text))
	return hex.EncodeToString(h.Sum(nil))
}

func requestMAC(key []byte, method, route, timestamp, nonce, digest, grant, encoding string) string {
	return MAC(key, strings.Join([]string{method, route, timestamp, nonce, digest, grant, encoding}, "|"))
}

func certificate(data string) (tls.Certificate, string, error) {
	crt := filepath.Join(data, "device.crt")
	keyPath := filepath.Join(data, "device.key")
	pair, e := tls.LoadX509KeyPair(crt, keyPath)
	if e != nil {
		key, e := rsa.GenerateKey(rand.Reader, 2048)
		if e != nil {
			return pair, "", e
		}
		serial, e := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
		if e != nil {
			return pair, "", e
		}
		template := x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "LanProjectSync"}, NotBefore: time.Now().Add(-24 * time.Hour), NotAfter: time.Now().AddDate(10, 0, 0), KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
		der, e := x509.CreateCertificate(rand.Reader, &template, &template, &key.PublicKey, key)
		if e != nil {
			return pair, "", e
		}
		if e = os.WriteFile(crt, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600); e != nil {
			return pair, "", e
		}
		encoded, _ := x509.MarshalPKCS8PrivateKey(key)
		if e = os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: encoded}), 0600); e != nil {
			return pair, "", e
		}
		pair, e = tls.LoadX509KeyPair(crt, keyPath)
		if e != nil {
			return pair, "", e
		}
	}
	return pair, Digest(pair.Certificate[0]), nil
}
