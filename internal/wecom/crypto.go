package wecom

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
)

// Signature 将 token、timestamp、nonce、encrypt 字典序拼接后取 SHA1。
func Signature(token, timestamp, nonce, encrypted string) string {
	arr := []string{token, timestamp, nonce, encrypted}
	sort.Strings(arr)
	h := sha1.New()
	_, _ = h.Write([]byte(strings.Join(arr, "")))
	return hex.EncodeToString(h.Sum(nil))
}

// VerifySignature 恒定时间比较签名。
func VerifySignature(token, timestamp, nonce, encrypted, signature string) bool {
	expected := Signature(token, timestamp, nonce, encrypted)
	return subtle.ConstantTimeCompare([]byte(expected), []byte(signature)) == 1
}

func Decrypt(encodingAESKey, encrypted string) ([]byte, string, error) {
	key, err := decodeKey(encodingAESKey)
	if err != nil {
		return nil, "", err
	}
	data, err := base64.StdEncoding.DecodeString(encrypted)
	if err != nil {
		return nil, "", fmt.Errorf("密文 base64 解码失败: %w", err)
	}
	if len(data) == 0 || len(data)%aes.BlockSize != 0 {
		return nil, "", errors.New("密文长度不合法")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, "", err
	}
	plain := make([]byte, len(data))
	cipher.NewCBCDecrypter(block, key[:aes.BlockSize]).CryptBlocks(plain, data)
	plain, err = pkcs7Unpad(plain, 32)
	if err != nil {
		return nil, "", err
	}
	if len(plain) < 20 {
		return nil, "", errors.New("明文长度不合法")
	}
	msgLen := int(binary.BigEndian.Uint32(plain[16:20]))
	if msgLen < 0 || 20+msgLen > len(plain) {
		return nil, "", errors.New("明文消息长度不合法")
	}
	msg := plain[20 : 20+msgLen]
	corpID := string(plain[20+msgLen:])
	return msg, corpID, nil
}

func Encrypt(encodingAESKey string, msg []byte, corpID string) (string, error) {
	key, err := decodeKey(encodingAESKey)
	if err != nil {
		return "", err
	}
	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		return "", err
	}
	var buf bytes.Buffer
	buf.Write(random)
	var l [4]byte
	binary.BigEndian.PutUint32(l[:], uint32(len(msg)))
	buf.Write(l[:])
	buf.Write(msg)
	buf.WriteString(corpID)

	// 企微要求按 32 字节块做 PKCS#7 填充。
	plain := pkcs7Pad(buf.Bytes(), 32)
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	out := make([]byte, len(plain))
	cipher.NewCBCEncrypter(block, key[:aes.BlockSize]).CryptBlocks(out, plain)
	return base64.StdEncoding.EncodeToString(out), nil
}

func decodeKey(encodingAESKey string) ([]byte, error) {
	if encodingAESKey == "" {
		return nil, errors.New("encodingAESKey 未配置")
	}
	key, err := base64.StdEncoding.DecodeString(encodingAESKey + "=")
	if err != nil {
		return nil, fmt.Errorf("encodingAESKey 解码失败: %w", err)
	}
	if len(key) != 32 {
		return nil, fmt.Errorf("encodingAESKey 长度应为 32 字节，实际 %d", len(key))
	}
	return key, nil
}

func pkcs7Pad(data []byte, blockSize int) []byte {
	padding := blockSize - len(data)%blockSize
	return append(data, bytes.Repeat([]byte{byte(padding)}, padding)...)
}

func pkcs7Unpad(data []byte, blockSize int) ([]byte, error) {
	length := len(data)
	if length == 0 || length%blockSize != 0 {
		return nil, errors.New("填充长度不合法")
	}
	pad := int(data[length-1])
	if pad == 0 || pad > blockSize || pad > length {
		return nil, errors.New("填充内容不合法")
	}
	for _, b := range data[length-pad:] {
		if int(b) != pad {
			return nil, errors.New("填充内容不合法")
		}
	}
	return data[:length-pad], nil
}
