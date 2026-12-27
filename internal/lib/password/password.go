package password

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/argon2"
)

// 参数是 OWASP 给 argon2id 推荐的下限。
const (
	memoryKiB   = 19 * 1024
	iterations  = 2
	parallelism = 1
	saltBytes   = 16
	keyBytes    = 32
)

var prefix = fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$", argon2.Version, memoryKiB, iterations, parallelism)

var ErrMalformed = errors.New("密码哈希的格式不对")

func Hash(password string) string {
	salt := make([]byte, saltBytes)
	_, _ = rand.Read(salt)
	key := argon2.IDKey([]byte(password), salt, iterations, memoryKiB, parallelism, keyBytes)
	return prefix + base64.RawStdEncoding.EncodeToString(salt) + "$" + base64.RawStdEncoding.EncodeToString(key)
}

// 只认参数和 Hash 一样的哈希，这样存储里的哈希改不了要算多少内存。
func Verify(encoded, password string) (bool, error) {
	rest, ok := strings.CutPrefix(encoded, prefix)
	if !ok {
		return false, ErrMalformed
	}
	saltText, keyText, ok := strings.Cut(rest, "$")
	if !ok {
		return false, ErrMalformed
	}
	salt, err := base64.RawStdEncoding.DecodeString(saltText)
	if err != nil {
		return false, ErrMalformed
	}
	key, err := base64.RawStdEncoding.DecodeString(keyText)
	if err != nil || len(key) != keyBytes {
		return false, ErrMalformed
	}
	got := argon2.IDKey([]byte(password), salt, iterations, memoryKiB, parallelism, keyBytes)
	return subtle.ConstantTimeCompare(got, key) == 1, nil
}

// 去掉了容易看错的 0、O、1、l 和 I。
const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789"

func Generate(length int) string {
	b := make([]byte, length)
	for i := range b {
		b[i] = alphabet[randomIndex(len(alphabet))]
	}
	return string(b)
}

// 拒绝落在最后一段不完整区间里的字节，每个字符的概率才一样。
func randomIndex(n int) int {
	limit := 256 - 256%n
	var one [1]byte
	for {
		_, _ = rand.Read(one[:])
		if int(one[0]) < limit {
			return int(one[0]) % n
		}
	}
}
