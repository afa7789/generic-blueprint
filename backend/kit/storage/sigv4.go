package storage

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// SigV4 primitives, implemented without the AWS SDK so the kit stays a
// dependency-free module. The same signer powers the internal client (an
// Authorization header per request) and the presign client (signature in the
// query string).

const (
	amzDateFormat    = "20060102T150405Z"
	shortDateFormat  = "20060102"
	unsignedPayload  = "UNSIGNED-PAYLOAD"
	emptyPayloadHash = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	amzAlgorithm     = "AWS4-HMAC-SHA256"
)

func hmacSHA256(key, data []byte) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write(data)
	return mac.Sum(nil)
}

func hexSHA256(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func deriveSigningKey(secret, date, region, service string) []byte {
	kDate := hmacSHA256([]byte("AWS4"+secret), []byte(date))
	kRegion := hmacSHA256(kDate, []byte(region))
	kService := hmacSHA256(kRegion, []byte(service))
	return hmacSHA256(kService, []byte("aws4_request"))
}

// awsEncode percent-encodes per SigV4 rules: unreserved characters pass, slash
// passes only when encodeSlash is false (path position).
func awsEncode(s string, encodeSlash bool) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9',
			c == '-', c == '_', c == '.', c == '~':
			b.WriteByte(c)
		case c == '/' && !encodeSlash:
			b.WriteByte(c)
		default:
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// canonicalQuery renders the query string in SigV4 canonical form and returns
// it, so the same bytes can be used as the request's actual RawQuery.
func canonicalQuery(values url.Values) string {
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		vs := append([]string(nil), values[k]...)
		sort.Strings(vs)
		for _, v := range vs {
			parts = append(parts, awsEncode(k, true)+"="+awsEncode(v, true))
		}
	}
	return strings.Join(parts, "&")
}

func credentialScope(date, region, service string) string {
	return date + "/" + region + "/" + service + "/aws4_request"
}

func stringToSign(amzDate, scope, canonicalRequest string) string {
	return amzAlgorithm + "\n" + amzDate + "\n" + scope + "\n" + hexSHA256([]byte(canonicalRequest))
}

func signRequest(req *http.Request, payloadHash string, accessKey, secret, region string, now time.Time) {
	amzDate := now.UTC().Format(amzDateFormat)
	date := now.UTC().Format(shortDateFormat)
	req.Header.Set("X-Amz-Date", amzDate)
	req.Header.Set("X-Amz-Content-Sha256", payloadHash)

	canonicalHeaders := "host:" + req.URL.Host + "\n" +
		"x-amz-content-sha256:" + payloadHash + "\n" +
		"x-amz-date:" + amzDate + "\n"
	signedHeaders := "host;x-amz-content-sha256;x-amz-date"

	canonicalRequest := req.Method + "\n" +
		awsEncode(req.URL.Path, false) + "\n" +
		canonicalQuery(req.URL.Query()) + "\n" +
		canonicalHeaders + "\n" + signedHeaders + "\n" + payloadHash

	scope := credentialScope(date, region, "s3")
	signature := hex.EncodeToString(hmacSHA256(
		deriveSigningKey(secret, date, region, "s3"),
		[]byte(stringToSign(amzDate, scope, canonicalRequest)),
	))

	req.Header.Set("Authorization", amzAlgorithm+" Credential="+accessKey+"/"+scope+
		", SignedHeaders="+signedHeaders+", Signature="+signature)
}

// presignQuery returns the signed query string for a presigned URL.
func presignQuery(method string, u *url.URL, accessKey, secret, region string, expires time.Duration, now time.Time) string {
	amzDate := now.UTC().Format(amzDateFormat)
	date := now.UTC().Format(shortDateFormat)
	scope := credentialScope(date, region, "s3")

	q := u.Query()
	q.Set("X-Amz-Algorithm", amzAlgorithm)
	q.Set("X-Amz-Credential", accessKey+"/"+scope)
	q.Set("X-Amz-Date", amzDate)
	q.Set("X-Amz-Expires", strconv.Itoa(int(expires.Seconds())))
	q.Set("X-Amz-SignedHeaders", "host")

	query := canonicalQuery(q)
	canonicalHeaders := "host:" + u.Host + "\n"
	canonicalRequest := method + "\n" + awsEncode(u.Path, false) + "\n" + query + "\n" +
		canonicalHeaders + "\n" + "host" + "\n" + unsignedPayload

	signature := hex.EncodeToString(hmacSHA256(
		deriveSigningKey(secret, date, region, "s3"),
		[]byte(stringToSign(amzDate, scope, canonicalRequest)),
	))
	return query + "&X-Amz-Signature=" + signature
}
