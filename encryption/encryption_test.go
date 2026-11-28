package encryption

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"fmt"
	"io"
	"strings"
	"testing"

	"file-compressor/constants"
)

var input []byte = []byte("Hello world")
var password string = "test1234"
var fatalEncrPassErr string = "failed to encrypt data with password: %v"
var fatalDecrPassErr string = "failed to decrypt data with password: %v"

const DECRYPT_SHOULD_FAIL = "should have failed"

func TestEncryptWithPassword(t *testing.T) {

	reader := bytes.NewReader(input)

	encryptedData := bytes.NewBuffer([]byte{})

	err := EncryptStream(reader, encryptedData, password)
	if err != nil {
		t.Fatalf(fatalEncrPassErr, err)
	}

	decryptedData := bytes.NewBuffer([]byte{})
	encryptedReader := bytes.NewReader(encryptedData.Bytes())

	err = DecryptStream(encryptedReader, decryptedData, password)
	if err != nil {
		t.Fatalf(fatalDecrPassErr, err)
	}

	if decryptedData.String() != string(input) {
		t.Fatalf("decrypted data does not match original data: decrypted(%v) != test(%v)", decryptedData.String(), input)
	}
}

func TestEncryptWithoutPassword(t *testing.T) {

	reader := bytes.NewReader(input)

	encryptedData := bytes.NewBuffer([]byte{})

	err := EncryptStream(reader, encryptedData, "")
	if err != nil {
		t.Fatalf(fatalEncrPassErr, err)
	}

	decryptedData := bytes.NewBuffer([]byte{})
	encryptedReader := bytes.NewReader(encryptedData.Bytes())

	err = DecryptStream(encryptedReader, decryptedData, "")
	if err != nil {
		t.Fatalf(fatalDecrPassErr, err)
	}

	if decryptedData.String() != string(input) {
		t.Fatalf("decrypted data does not match original data: decrypted(%v) != test(%v)", decryptedData.String(), input)
	}
}

func TestDecryptInvalidData(t *testing.T) {

	reader := bytes.NewReader(input)

	encryptedData := bytes.NewBuffer([]byte{})

	err := EncryptStream(reader, encryptedData, "")
	if err != nil {
		t.Fatalf(fatalEncrPassErr, err)
	}

	// write 3 in index 0 to make the data invalid
	encryptedData.Bytes()[0] = 3

	decryptedData := bytes.NewBuffer([]byte{})
	encryptedReader := bytes.NewReader(encryptedData.Bytes())

	err = DecryptStream(encryptedReader, decryptedData, "")
	if err == nil {
		t.Fatal(DECRYPT_SHOULD_FAIL)
	}
}

func TestDecryptInvalidPassword(t *testing.T) {

	reader := bytes.NewReader(input)

	encryptedData := bytes.NewBuffer([]byte{})

	err := EncryptStream(reader, encryptedData, password)
	if err != nil {
		t.Fatalf(fatalEncrPassErr, err)
	}

	decryptedData := bytes.NewBuffer([]byte{})
	encryptedReader := bytes.NewReader(encryptedData.Bytes())

	err = DecryptStream(encryptedReader, decryptedData, "invalid")
	if err == nil {
		t.Fatal(DECRYPT_SHOULD_FAIL)
	}

	fmt.Printf("Error successfully caught: %v\n", err)
}

func TestEncryptWithPassDecryptWithNoPass(t *testing.T) {

	reader := bytes.NewReader(input)

	encryptedData := bytes.NewBuffer([]byte{})

	err := EncryptStream(reader, encryptedData, password)
	if err != nil {
		t.Fatalf(fatalEncrPassErr, err)
	}

	decryptedData := bytes.NewBuffer([]byte{})
	encryptedReader := bytes.NewReader(encryptedData.Bytes())

	err = DecryptStream(encryptedReader, decryptedData, "")
	if err == nil {
		t.Fatal(DECRYPT_SHOULD_FAIL)
	}

	fmt.Printf("Error successfully caught: %v\n", err)
}

func encrypt(t *testing.T, data []byte, pass string) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := EncryptStream(bytes.NewReader(data), &out, pass); err != nil {
		t.Fatalf(fatalEncrPassErr, err)
	}
	return out.Bytes()
}

func TestChunkBoundaries(t *testing.T) {
	for _, size := range []int{0, 1, chunkSize - 1, chunkSize, chunkSize + 1, 2 * chunkSize, 3*chunkSize + 7} {
		data := make([]byte, size)
		rand.Read(data)
		enc := encrypt(t, data, password)
		var dec bytes.Buffer
		if err := DecryptStream(bytes.NewReader(enc), &dec, password); err != nil {
			t.Fatalf("size %d: %v", size, err)
		}
		if !bytes.Equal(dec.Bytes(), data) {
			t.Fatalf("size %d: round trip mismatch", size)
		}
	}
}

func TestTamperDetected(t *testing.T) {
	data := make([]byte, 2*chunkSize+100)
	enc := encrypt(t, data, password)
	header := 1 + saltSize + 12
	full := chunkSize + 16

	flipped := append([]byte(nil), enc...)
	flipped[len(flipped)/2] ^= 1

	cases := map[string][]byte{
		"flipped bit":         flipped,
		"truncated mid-chunk": enc[:len(enc)-10],
		"dropped final chunk": enc[:header+2*full],
		"dropped middle":      append(append([]byte(nil), enc[:header+full]...), enc[header+2*full:]...),
		"trailing garbage":    append(append([]byte(nil), enc...), 0),
	}
	for name, c := range cases {
		if err := DecryptStream(bytes.NewReader(c), io.Discard, password); err == nil {
			t.Errorf("%s: %s", name, DECRYPT_SHOULD_FAIL)
		}
	}
}

// legacy archives (marker 57): zero-padded password key, one nonce for all 256-byte chunks
func TestLegacyDecrypt(t *testing.T) {
	data := make([]byte, 1000)
	rand.Read(data)
	key := []byte(password + strings.Repeat("0", 32-len(password)))
	block, _ := aes.NewCipher(key)
	gcm, _ := cipher.NewGCM(block)
	nonce := make([]byte, gcm.NonceSize())
	enc := append([]byte{constants.PASSWORD}, nonce...)
	for i := 0; i < len(data); i += legacyChunk {
		enc = gcm.Seal(enc, nonce, data[i:min(i+legacyChunk, len(data))], nil)
	}
	var dec bytes.Buffer
	if err := DecryptStream(bytes.NewReader(enc), &dec, password); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(dec.Bytes(), data) {
		t.Fatal("legacy round trip mismatch")
	}
}
