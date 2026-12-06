package store

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"strings"
)

// KeySize 是 secret.key 的长度。
const KeySize = 32

const sealedPrefix = "enc:v1:"

// ErrUndecryptable：密文解不开（secret.key 换过，或者密文被改过）。调用方把对应的凭证
// 标为需要重新填写，原密文保留（docs/m1/01-plan.md §4.4）。
var ErrUndecryptable = errors.New("can't decrypt: secret.key doesn't match")

// Sealer 用 secret.key 做 AES-256-GCM，加密凭证字段。这层加密只防备份、同步盘里的
// 文件单独泄露，不是访问控制：密钥就在同一个数据目录里。
type Sealer struct{ aead cipher.AEAD }

// NewSealer 用 32 字节的 key 建一个 Sealer。
func NewSealer(key []byte) (*Sealer, error) {
	if len(key) != KeySize {
		return nil, errors.New("store: secret key must be 32 bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Sealer{aead: aead}, nil
}

// Seal 把 plaintext 加密成 "enc:v1:<base64(nonce|密文)>"。
func (s *Sealer) Seal(plaintext []byte) string {
	nonce := make([]byte, s.aead.NonceSize(), s.aead.NonceSize()+len(plaintext)+s.aead.Overhead())
	if _, err := rand.Read(nonce); err != nil {
		panic(err)
	}
	out := s.aead.Seal(nonce, nonce, plaintext, []byte(sealedPrefix))
	return sealedPrefix + base64.RawStdEncoding.EncodeToString(out)
}

// Open 解开 Seal 的结果。
func (s *Sealer) Open(sealed string) ([]byte, error) {
	rest, ok := strings.CutPrefix(sealed, sealedPrefix)
	if !ok {
		return nil, errors.New("store: not a sealed value")
	}
	b, err := base64.RawStdEncoding.DecodeString(rest)
	if err != nil || len(b) < s.aead.NonceSize() {
		return nil, ErrUndecryptable
	}
	n := s.aead.NonceSize()
	out, err := s.aead.Open(nil, b[:n], b[n:], []byte(sealedPrefix))
	if err != nil {
		return nil, ErrUndecryptable
	}
	return out, nil
}

// IsSealed 报告 s 是不是 Seal 的结果。
func IsSealed(s string) bool { return strings.HasPrefix(s, sealedPrefix) }
