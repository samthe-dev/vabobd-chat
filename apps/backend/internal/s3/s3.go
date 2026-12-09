// Package s3 implements the minimal AWS Signature Version 4 signing needed
// for Cloudflare R2 (S3-compatible): presigned GET/PUT URLs and signed
// requests. R2 is S3-compatible, so no AWS SDK dependency is needed.
package s3

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

type Client struct {
	AccountID string
	AccessKey string
	SecretKey string
	Bucket    string
	HTTP      *http.Client
}

func (c *Client) endpoint() string {
	return "https://" + c.AccountID + ".r2.cloudflarestorage.com"
}

func (c *Client) objectURL(key string) string {
	return c.endpoint() + "/" + c.Bucket + "/" + key
}

func hmacSHA256(key []byte, data string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(data))
	return h.Sum(nil)
}

func (c *Client) signingKey(t time.Time) []byte {
	kDate := hmacSHA256([]byte("AWS4"+c.SecretKey), t.Format("20060102"))
	kRegion := hmacSHA256(kDate, "auto")
	kService := hmacSHA256(kRegion, "s3")
	return hmacSHA256(kService, "aws4_request")
}

// Presign returns a presigned URL for method (GET or PUT) valid for ttl.
// extraHeaders are bound into the signature (e.g. content-type for PUT).
func (c *Client) Presign(method, key string, ttl time.Duration, extraHeaders map[string]string) (string, error) {
	now := time.Now().UTC()
	amzDate := now.Format("20060102T150405Z")
	dateStamp := now.Format("20060102")
	region, service := "auto", "s3"

	u, err := url.Parse(c.objectURL(key))
	if err != nil {
		return "", err
	}
	// Canonical headers must be sorted by name (SigV4): collect host plus
	// any extra signed headers, then emit in sorted order.
	headers := map[string]string{"host": u.Host}
	for h, v := range extraHeaders {
		headers[strings.ToLower(h)] = strings.TrimSpace(v)
	}
	names := make([]string, 0, len(headers))
	for h := range headers {
		names = append(names, h)
	}
	sort.Strings(names)
	var canonicalHeaders strings.Builder
	for _, h := range names {
		canonicalHeaders.WriteString(h + ":" + headers[h] + "\n")
	}

	q := u.Query()
	q.Set("X-Amz-Algorithm", "AWS4-HMAC-SHA256")
	q.Set("X-Amz-Credential", c.AccessKey+"/"+dateStamp+"/"+region+"/"+service+"/aws4_request")
	q.Set("X-Amz-Date", amzDate)
	q.Set("X-Amz-Expires", fmt.Sprintf("%d", int(ttl.Seconds())))
	q.Set("X-Amz-SignedHeaders", strings.Join(names, ";"))
	u.RawQuery = q.Encode()

	canonicalRequest := strings.Join([]string{
		method, u.EscapedPath(), u.RawQuery, canonicalHeaders.String(),
		strings.Join(names, ";"), "UNSIGNED-PAYLOAD",
	}, "\n")
	scope := dateStamp + "/" + region + "/" + service + "/aws4_request"
	hash := sha256.Sum256([]byte(canonicalRequest))
	stringToSign := "AWS4-HMAC-SHA256\n" + amzDate + "\n" + scope + "\n" + hex.EncodeToString(hash[:])
	signature := hex.EncodeToString(hmacSHA256(c.signingKey(now), stringToSign))
	q.Set("X-Amz-Signature", signature)
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// Get downloads an object with a signed Authorization header.
func (c *Client) Get(ctx context.Context, key string) ([]byte, error) {
	now := time.Now().UTC()
	amzDate := now.Format("20060102T150405Z")
	dateStamp := now.Format("20060102")
	u := c.objectURL(key)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	payloadHash := sha256.Sum256(nil)
	req.Header.Set("X-Amz-Date", amzDate)
	req.Header.Set("X-Amz-Content-Sha256", hex.EncodeToString(payloadHash[:]))
	canonicalRequest := "GET\n/" + c.Bucket + "/" + key + "\n\nhost:" + req.Host + "\n" +
		"x-amz-content-sha256:" + hex.EncodeToString(payloadHash[:]) + "\n" +
		"x-amz-date:" + amzDate + "\n\n" +
		"host;x-amz-content-sha256;x-amz-date\n" + hex.EncodeToString(payloadHash[:])
	scope := dateStamp + "/auto/s3/aws4_request"
	hash := sha256.Sum256([]byte(canonicalRequest))
	stringToSign := "AWS4-HMAC-SHA256\n" + amzDate + "\n" + scope + "\n" + hex.EncodeToString(hash[:])
	sig := hex.EncodeToString(hmacSHA256(c.signingKey(now), stringToSign))
	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+c.AccessKey+"/"+scope+
		", SignedHeaders=host;x-amz-content-sha256;x-amz-date, Signature="+sig)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("r2 get %s: status %d", key, resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 64<<20))
}

// Put uploads an object with a signed Authorization header.
func (c *Client) Put(ctx context.Context, key, contentType string, body []byte) error {
	now := time.Now().UTC()
	amzDate := now.Format("20060102T150405Z")
	dateStamp := now.Format("20060102")
	u := c.objectURL(key)
	payloadHash := sha256.Sum256(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, u, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("X-Amz-Date", amzDate)
	req.Header.Set("X-Amz-Content-Sha256", hex.EncodeToString(payloadHash[:]))
	canonicalRequest := "PUT\n/" + c.Bucket + "/" + key + "\n\n" +
		"content-type:" + contentType + "\n" +
		"host:" + req.Host + "\n" +
		"x-amz-content-sha256:" + hex.EncodeToString(payloadHash[:]) + "\n" +
		"x-amz-date:" + amzDate + "\n\n" +
		"content-type;host;x-amz-content-sha256;x-amz-date\n" + hex.EncodeToString(payloadHash[:])
	scope := dateStamp + "/auto/s3/aws4_request"
	hash := sha256.Sum256([]byte(canonicalRequest))
	stringToSign := "AWS4-HMAC-SHA256\n" + amzDate + "\n" + scope + "\n" + hex.EncodeToString(hash[:])
	sig := hex.EncodeToString(hmacSHA256(c.signingKey(now), stringToSign))
	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+c.AccessKey+"/"+scope+
		", SignedHeaders=content-type;host;x-amz-content-sha256;x-amz-date, Signature="+sig)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("r2 put %s: status %d", key, resp.StatusCode)
	}
	return nil
}

// Delete removes an object with a signed Authorization header.
func (c *Client) Delete(ctx context.Context, key string) error {
	now := time.Now().UTC()
	amzDate := now.Format("20060102T150405Z")
	dateStamp := now.Format("20060102")
	u := c.objectURL(key)
	payloadHash := sha256.Sum256(nil)
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("X-Amz-Date", amzDate)
	req.Header.Set("X-Amz-Content-Sha256", hex.EncodeToString(payloadHash[:]))
	canonicalRequest := "DELETE\n/" + c.Bucket + "/" + key + "\n\nhost:" + req.Host + "\n" +
		"x-amz-content-sha256:" + hex.EncodeToString(payloadHash[:]) + "\n" +
		"x-amz-date:" + amzDate + "\n\n" +
		"host;x-amz-content-sha256;x-amz-date\n" + hex.EncodeToString(payloadHash[:])
	scope := dateStamp + "/auto/s3/aws4_request"
	hash := sha256.Sum256([]byte(canonicalRequest))
	stringToSign := "AWS4-HMAC-SHA256\n" + amzDate + "\n" + scope + "\n" + hex.EncodeToString(hash[:])
	sig := hex.EncodeToString(hmacSHA256(c.signingKey(now), stringToSign))
	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+c.AccessKey+"/"+scope+
		", SignedHeaders=host;x-amz-content-sha256;x-amz-date, Signature="+sig)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 && resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("r2 delete %s: status %d", key, resp.StatusCode)
	}
	return nil
}
