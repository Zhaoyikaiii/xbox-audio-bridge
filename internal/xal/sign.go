package xal

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"encoding/asn1"
	"encoding/base64"
	"encoding/binary"
	"math/big"
	"time"
)

var b64 = base64.RawURLEncoding.EncodeToString

func proof(k *ecdsa.PrivateKey) map[string]string {
	return map[string]string{"use": "sig", "alg": "ES256", "kty": "EC", "crv": "P-256",
		"x": b64(k.X.FillBytes(make([]byte, 32))), "y": b64(k.Y.FillBytes(make([]byte, 32)))}
}

// XAL signs the URL pathname only. Separators belong to the preimage, not
// the transmitted version || FILETIME || IEEE P1363 signature.
func signature(key *ecdsa.PrivateKey, now time.Time, path, auth string, body []byte) (string, error) {
	var header [76]byte
	binary.BigEndian.PutUint32(header[:], 1)
	binary.BigEndian.PutUint64(header[4:], uint64(now.Unix()+11644473600)*10000000)
	h := sha256.New()
	h.Write(header[:4])
	h.Write([]byte{0})
	h.Write(header[4:12])
	h.Write([]byte("\x00POST\x00" + path + "\x00" + auth + "\x00"))
	h.Write(body)
	h.Write([]byte{0})
	// RFC 6979 makes the header reproducible for a fixed key, body and time.
	der, err := key.Sign(nil, h.Sum(nil), crypto.SHA256)
	if err != nil {
		return "", err
	}
	var sig struct{ R, S *big.Int }
	if _, err = asn1.Unmarshal(der, &sig); err != nil {
		return "", err
	}
	sig.R.FillBytes(header[12:44])
	sig.S.FillBytes(header[44:])
	return base64.StdEncoding.EncodeToString(header[:]), nil
}

func randomString(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return b64(b)
}
