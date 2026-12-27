package encryption

import (
	"crypto/aes"
	"crypto/cipher"
	"errors"
)

var ErrInvalid = errors.New("密文无效")

type Box struct {
	aead cipher.AEAD
}

// aes.NewCipher 只在密钥长度不对时出错，NewGCMWithRandomNonce 只在 block 不是 AES 时出错。
func New(key [32]byte) *Box {
	block, _ := aes.NewCipher(key[:])
	aead, _ := cipher.NewGCMWithRandomNonce(block)
	return &Box{aead: aead}
}

// Open 时必须给出同样的 additional，否则解不开。
func (b *Box) Seal(plaintext, additional []byte) []byte {
	return b.aead.Seal(nil, nil, plaintext, additional)
}

func (b *Box) Open(sealed, additional []byte) ([]byte, error) {
	plain, err := b.aead.Open(nil, nil, sealed, additional)
	if err != nil {
		return nil, ErrInvalid
	}
	return plain, nil
}
