package main

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Only the fields required for a site-specific HTTPS cookie jar are retained.
type cloudPayload struct {
	Cookies map[string][]struct {
		Name, Value, Domain, Path string
		Expiration                float64 `json:"expirationDate"`
	} `json:"cookie_data"`
}

func (p cloudPayload) forSite(u *url.URL, now time.Time) []*http.Cookie {
	if u.Scheme != "https" {
		return nil
	}
	out := []*http.Cookie{}
	seen := map[string]bool{}
	for _, group := range p.Cookies {
		for _, v := range group {
			if !strings.EqualFold(strings.TrimPrefix(v.Domain, "."), u.Hostname()) || !strings.HasPrefix(v.Path, "/") || seen[v.Name+"\x00"+v.Path] {
				continue
			}
			expires := now.Add(24 * time.Hour)
			if v.Expiration > 0 {
				expires = time.Unix(int64(v.Expiration), 0)
			}
			if !expires.After(now) {
				continue
			}
			c := &http.Cookie{Name: v.Name, Value: v.Value, Path: v.Path, Secure: true, HttpOnly: true, Expires: expires}
			if c.Valid() != nil {
				continue
			}
			seen[v.Name+"\x00"+v.Path] = true
			out = append(out, c)
		}
	}
	return out
}

// Compatibility with CookieCloud's two official wire formats. Never log payloads.
func cloudData(body []byte, user, password string) (cloudPayload, error) {
	var env struct {
		Encrypted string `json:"encrypted"`
		Kind      string `json:"crypto_type"`
	}
	var out cloudPayload
	invalid := errors.New("不支持的同步格式或密码错误")
	if json.Unmarshal(body, &env) != nil {
		return out, invalid
	}
	data, e := base64.StdEncoding.DecodeString(env.Encrypted)
	if e != nil || len(data) == 0 || len(data)%aes.BlockSize != 0 {
		return out, invalid
	}
	sum := md5.Sum([]byte(user + "-" + password))
	key := []byte(hex.EncodeToString(sum[:])[:16])
	iv := make([]byte, aes.BlockSize)
	switch env.Kind {
	case "aes-128-cbc-fixed":
	case "legacy", "":
		if len(data) < 32 || string(data[:8]) != "Salted__" {
			return out, invalid
		}
		salt := data[8:16]
		data = data[16:]
		var prev, material []byte
		for len(material) < 48 {
			h := md5.New()
			h.Write(prev)
			h.Write(key)
			h.Write(salt)
			prev = h.Sum(nil)
			material = append(material, prev...)
		}
		key, iv = material[:32], material[32:]
	default:
		return out, invalid
	}
	block, e := aes.NewCipher(key)
	if e != nil {
		return out, invalid
	}
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(data, data)
	defer clear(data)
	pad := int(data[len(data)-1])
	if pad < 1 || pad > 16 || !bytes.HasSuffix(data, bytes.Repeat([]byte{byte(pad)}, pad)) {
		return out, invalid
	}
	if json.Unmarshal(data[:len(data)-pad], &out) != nil || out.Cookies == nil {
		return cloudPayload{}, invalid
	}
	return out, nil
}
