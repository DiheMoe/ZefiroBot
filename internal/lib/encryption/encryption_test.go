package encryption

import (
	"bytes"
	"encoding/base64"
	"testing"
)

func TestKeysAlreadyStoredInTheDatabaseStillOpen(t *testing.T) {
	box := New([32]byte(bytes.Repeat([]byte{7}, 32)))
	// 这段密文由 cipher.NewGCM 加上自己生成的 12 字节 nonce 写成，数据库里已经存着的 key 都是这个格式。
	stored, err := base64.StdEncoding.DecodeString("CQkJCQkJCQkJCQkJVO6p9dCE7ADQC/sLy5nCqbHUTpFRiJiyCjH50XN4jq767lZ8N4G+00g=")
	if err != nil {
		t.Fatal(err)
	}
	plain, err := box.Open(stored, []byte("provider:1"))
	if err != nil || string(plain) != "sk-ant-api03-saved-before" {
		t.Fatalf("Open = %q, %v, want the key sealed by the earlier format", plain, err)
	}
}
