package lzma

import (
	"bytes"
	"encoding/binary"
	"file-compressor/constants"
	"file-compressor/utils"
	"fmt"
	"io"
)

const (
	MaxWindowSize = 4096 // Size of sliding window
	MinMatchLen   = 3    // Minimum length for a match
)

type Match struct {
	offset int
	length int
}

func compressData(input io.Reader, output io.Writer) (uint64, error) {
	return compressDataWithProgress(input, output, "", nil)
}

// compressDataWithProgress is the enhanced version that supports progress reporting
func compressDataWithProgress(input io.Reader, output io.Writer, fileName string, progressCallback utils.ProgressCallback) (uint64, error) {
	var inBuf bytes.Buffer
	if _, err := inBuf.ReadFrom(input); err != nil {
		return 0, err
	}
	data := inBuf.Bytes()
	totalBytes := len(data)

	var outBuf bytes.Buffer
	pos := 0
	dictionary := make(map[uint64]int)
	const checkpoint = 64 * 1024
	nextCheckpoint := checkpoint

	for pos < len(data) {
		match := findLongestMatch(data, pos, dictionary)
		if match.length >= MinMatchLen {
			outBuf.WriteByte(1)
			binary.Write(&outBuf, binary.BigEndian, uint16(match.offset))
			outBuf.WriteByte(byte(match.length))

			for i := 0; i < match.length; i++ {
				updateDictionary(data, pos+i, dictionary)
			}
			pos += match.length
		} else {
			outBuf.WriteByte(0)
			outBuf.WriteByte(data[pos])
			updateDictionary(data, pos, dictionary)
			pos++
		}

		if pos >= nextCheckpoint || pos == totalBytes {
			nextCheckpoint = pos + checkpoint
			// Rebuild from the last window only: older entries can never match (offset > window),
			// so output is unchanged while memory stays bounded instead of growing with the file.
			dictionary = make(map[uint64]int)
			for i := max(0, pos-MaxWindowSize); i < pos; i++ {
				updateDictionary(data, i, dictionary)
			}

			// report per checkpoint, not per token: formatting a message per byte dominated runtime
			if progressCallback != nil {
				progress := float64(pos) / float64(totalBytes)
				progressCallback(progress, fmt.Sprintf("Compressing: %s (%.2f%%)", fileName, progress*100))
			}
		}
	}

	written, err := output.Write(outBuf.Bytes())
	return uint64(written), err
}

func decompressData(reader io.Reader, writer io.Writer, limiter uint64) error {
	return decompressDataWithProgress(reader, writer, limiter, "", nil)
}

// lzmaDecompressionState holds the state during LZMA decompression
type lzmaDecompressionState struct {
	outBuf   bytes.Buffer
	dataRead uint64
}

// decompressDataWithProgress is the enhanced version that supports progress reporting
func decompressDataWithProgress(reader io.Reader, writer io.Writer, limiter uint64, fileName string, progressCallback utils.ProgressCallback) error {
	state := &lzmaDecompressionState{}
	buf := make([]byte, constants.BUFFER_SIZE)

	for {
		if shouldStopDecompression(state.dataRead, limiter) {
			break
		}

		if err := processDecompressionStep(reader, &state.outBuf, buf, state, limiter, fileName, progressCallback); err != nil {
			if err == io.EOF {
				break
			}
			return err
		}
	}

	_, err := writer.Write(state.outBuf.Bytes())
	return err
}

// shouldStopDecompression checks if decompression should stop
func shouldStopDecompression(dataRead, limiter uint64) bool {
	return dataRead >= limiter // limiter 0 is an empty file, not "unlimited"
}

// processDecompressionStep processes a single step in LZMA decompression
func processDecompressionStep(reader io.Reader, outBuf *bytes.Buffer, buf []byte, state *lzmaDecompressionState, limiter uint64, fileName string, progressCallback utils.ProgressCallback) error {
	flag, err := readFlag(reader, buf)
	if err != nil {
		return err
	}

	state.dataRead++

	if err := processFlag(flag, reader, outBuf, buf); err != nil {
		return err
	}
	state.dataRead += flagDataReadIncrement(flag)

	// Report progress during decompression
	reportLZMADecompressionProgress(progressCallback, state.dataRead, limiter, fileName)

	return nil
}

// reportLZMADecompressionProgress reports the current LZMA decompression progress
func reportLZMADecompressionProgress(progressCallback utils.ProgressCallback, dataRead, limiter uint64, fileName string) {
	if progressCallback != nil && limiter > 0 {
		progress := float64(dataRead) / float64(limiter)
		if progress > 1.0 {
			progress = 1.0
		}
		progressCallback(progress, fmt.Sprintf("Decompressing: %s (%.2f%%)", fileName, progress*100))
	}
}

func processFlag(flag byte, reader io.Reader, outBuf *bytes.Buffer, buf []byte) error {
	if flag == 0 {
		return handleLiteral(reader, outBuf, buf)
	}
	return handleMatch(reader, outBuf, buf)
}

func flagDataReadIncrement(flag byte) uint64 {
	if flag == 0 {
		return 1
	}
	return 3
}

func readFlag(reader io.Reader, buf []byte) (byte, error) {
	_, err := io.ReadFull(reader, buf[:1])
	if err != nil {
		return 0, err
	}
	return buf[0], nil
}

func handleLiteral(reader io.Reader, outBuf *bytes.Buffer, buf []byte) error {
	_, err := io.ReadFull(reader, buf[:1])
	if err != nil {
		return err
	}
	outBuf.WriteByte(buf[0])
	return nil
}

func handleMatch(reader io.Reader, outBuf *bytes.Buffer, buf []byte) error {
	_, err := io.ReadFull(reader, buf[:3])
	if err != nil {
		return err
	}

	offset := int(binary.BigEndian.Uint16(buf[:2]))
	length := int(buf[2])

	if offset == 0 || offset > outBuf.Len() {
		return fmt.Errorf("invalid offset")
	}
	startPos := outBuf.Len() - offset
	for i := 0; i < length; i++ {
		outBuf.WriteByte(outBuf.Bytes()[startPos+i])
	}
	return nil
}

func findLongestMatch(data []byte, pos int, dict map[uint64]int) Match {
	if pos >= len(data) {
		return Match{0, 0}
	}

	maxLen := MinMatchLen - 1
	bestMatch := Match{0, 0}

	// the dictionary only holds keys of MinMatchLen..2*MinMatchLen bytes (see updateDictionary)
	for length := MinMatchLen; length <= MinMatchLen*2 && pos+length <= len(data); length++ {
		if prevPos, exists := dict[dictKey(data[pos:pos+length])]; exists {
			offset := pos - prevPos
			if offset <= MaxWindowSize && length > maxLen {
				maxLen = length
				bestMatch = Match{offset, length}
			}
		}
	}

	return bestMatch
}

func updateDictionary(data []byte, pos int, dict map[uint64]int) {
	maxSubstringLen := MinMatchLen * 2
	for length := MinMatchLen; length <= maxSubstringLen && pos+length <= len(data); length++ {
		dict[dictKey(data[pos:pos+length])] = pos
	}
}

// dictKey packs a substring of up to 7 bytes and its length into one map key,
// avoiding a string allocation per lookup. The length prefix keeps keys of different lengths distinct.
func dictKey(b []byte) uint64 {
	key := uint64(len(b))
	for _, c := range b {
		key = key<<8 | uint64(c)
	}
	return key
}
