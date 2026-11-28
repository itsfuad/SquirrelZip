package encryption

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"file-compressor/constants"
)

// Format after the marker byte constants.PASSWORD_V2:
//
//	salt (16) | base nonce (12) | chunk_0 | chunk_1 | ... | chunk_final
//
// Each chunk is AES-256-GCM over up to chunkSize plaintext bytes. Chunk i uses the
// base nonce XOR i (so no nonce is ever reused) and AAD = 1 for the final chunk, 0
// otherwise. The final chunk is always shorter than chunkSize (possibly empty), so a
// truncated, reordered or extended stream fails authentication.
const (
	chunkSize   = 64 * 1024
	saltSize    = 16
	kdfIter     = 600_000 // OWASP 2023 recommendation for PBKDF2-HMAC-SHA256
	legacyChunk = 256     // chunk size of the pre-v2 format
)

var errWrongPassword = errors.New("wrong password or corrupted file")

// EncryptStream writes a marker byte, then the reader's data: encrypted with the
// password, or copied as-is when password is empty.
func EncryptStream(reader io.Reader, writer io.Writer, password string) error {
	if password == "" {
		if _, err := writer.Write([]byte{constants.NO_PASSWORD}); err != nil {
			return err
		}
		_, err := io.Copy(writer, reader)
		return err
	}

	salt := make([]byte, saltSize)
	if _, err := rand.Read(salt); err != nil {
		return fmt.Errorf("failed to generate salt: %v", err)
	}
	gcm, err := newGCM(password, salt)
	if err != nil {
		return err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return fmt.Errorf("failed to generate nonce: %v", err)
	}

	header := append([]byte{constants.PASSWORD_V2}, salt...)
	if _, err := writer.Write(append(header, nonce...)); err != nil {
		return err
	}

	buf := make([]byte, chunkSize)
	for counter := uint64(0); ; counter++ {
		n, err := io.ReadFull(reader, buf)
		final := err == io.EOF || err == io.ErrUnexpectedEOF
		if err != nil && !final {
			return err
		}
		sealed := gcm.Seal(nil, chunkNonce(nonce, counter), buf[:n], chunkAAD(final))
		if _, err := writer.Write(sealed); err != nil {
			return err
		}
		if final {
			return nil
		}
	}
}

// DecryptStream reverses EncryptStream. Data is written as each chunk authenticates,
// so on error the writer may hold partial output that the caller must discard.
func DecryptStream(reader io.Reader, writer io.Writer, password string) error {
	marker := make([]byte, 1)
	if _, err := io.ReadFull(reader, marker); err != nil {
		return fmt.Errorf("failed to read metadata: %v", err)
	}

	switch marker[0] {
	case constants.NO_PASSWORD:
		_, err := io.Copy(writer, reader)
		return err
	case constants.PASSWORD_V2, constants.PASSWORD:
		if password == "" {
			return fmt.Errorf("password required for decryption")
		}
	default:
		return fmt.Errorf("not a SquirrelZip archive (invalid metadata)")
	}

	if marker[0] == constants.PASSWORD {
		return decryptLegacy(reader, writer, password)
	}

	salt := make([]byte, saltSize)
	if _, err := io.ReadFull(reader, salt); err != nil {
		return fmt.Errorf("failed to read salt: %v", err)
	}
	gcm, err := newGCM(password, salt)
	if err != nil {
		return err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(reader, nonce); err != nil {
		return fmt.Errorf("failed to read nonce: %v", err)
	}

	buf := make([]byte, chunkSize+gcm.Overhead())
	for counter := uint64(0); ; counter++ {
		n, err := io.ReadFull(reader, buf)
		if err == io.EOF {
			return fmt.Errorf("archive is truncated")
		}
		final := err == io.ErrUnexpectedEOF // only the final chunk is short
		if err != nil && !final {
			return err
		}
		plain, err := gcm.Open(nil, chunkNonce(nonce, counter), buf[:n], chunkAAD(final))
		if err != nil {
			return errWrongPassword
		}
		if _, err := writer.Write(plain); err != nil {
			return err
		}
		if final {
			return nil
		}
	}
}

func newGCM(password string, salt []byte) (cipher.AEAD, error) {
	key, err := pbkdf2.Key(sha256.New, password, salt, kdfIter, 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func chunkNonce(base []byte, counter uint64) []byte {
	nonce := append([]byte(nil), base...)
	tail := nonce[len(nonce)-8:]
	binary.BigEndian.PutUint64(tail, binary.BigEndian.Uint64(tail)^counter)
	return nonce
}

func chunkAAD(final bool) []byte {
	if final {
		return []byte{1}
	}
	return []byte{0}
}

// decryptLegacy reads archives written before v2 (password zero-padded to the key,
// one nonce for every 256-byte chunk). Kept read-only so old archives stay openable.
func decryptLegacy(reader io.Reader, writer io.Writer, password string) error {
	if len(password) > 32 {
		return errWrongPassword
	}
	key := make([]byte, 32)
	for i := range key {
		key[i] = '0'
	}
	copy(key, password)
	block, err := aes.NewCipher(key)
	if err != nil {
		return err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(reader, nonce); err != nil {
		return fmt.Errorf("failed to read nonce: %v", err)
	}
	buf := make([]byte, legacyChunk+gcm.Overhead())
	for {
		n, err := io.ReadFull(reader, buf)
		if err == io.EOF {
			return nil
		}
		if err != nil && err != io.ErrUnexpectedEOF {
			return err
		}
		plain, err := gcm.Open(nil, nonce, buf[:n], nil)
		if err != nil {
			return errWrongPassword
		}
		if _, err := writer.Write(plain); err != nil {
			return err
		}
	}
}
