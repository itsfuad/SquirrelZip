package compressor

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"file-compressor/compressor/hfc"
	"file-compressor/compressor/lzma"
	"file-compressor/constants"
	"file-compressor/utils"
)

func CheckCompressionAlgorithm(algo string) error {
	switch utils.Algorithm(algo) {
	case utils.HUFFMAN, utils.LZMA:
		return nil
	default:
		return fmt.Errorf(constants.UNSUPPORTED_ALGO, algo)
	}
}

// Compress compresses a list of files using the specified compression algorithm and saves the compressed file to the output directory.
//
// Parameters:
// - filenameStrs: A slice of strings containing the paths of the files to be compressed.
// - outputDir: A string specifying the directory where the compressed file will be saved. If not provided, a default directory will be used.
// - algorithm: A string specifying the compression algorithm to be used.
// - progressCallback: A callback function to report progress during compression.
//
// Returns:
// - A string representing the path of the compressed file.
// - A utils.FilesRatio struct containing the ratio of the original size to the compressed size.
// - An error if any issues occur during the compression process.
//
// The function performs the following steps:
// 1. Checks if the files in filenameStrs exist.
// 2. Verifies if the specified compression algorithm is supported.
// 3. Sets the default output directory if not provided.
// 4. Ensures the output directory exists, creating it if necessary.
// 5. Generates a valid name for the compressed file.
// 6. Creates the compressed file in the output directory.
// 7. Reads and compresses the input files using the specified algorithm.
// 8. Calculates the size ratio between the original and compressed files.
// 9. Returns the path of the compressed file, the size ratio, and any error encountered.
func Compress(filenameStrs []string, outputDir, algorithm string, progressCallback utils.ProgressCallback) (outputPath string, fileMeta utils.FilesRatio, err error) {
	//check if files exist
	for _, filenameStr := range filenameStrs {
		if _, err := os.Stat(filenameStr); err != nil {
			return "", fileMeta, fmt.Errorf("cannot read '%s': %v", filenameStr, err)
		}
	}

	// Check if the compression algorithm is supported
	if err := CheckCompressionAlgorithm(algorithm); err != nil {
		return "", fileMeta, err
	}

	// Set default output directory if not provided
	setOutputDir(&outputDir, filenameStrs[0])

	// Check if the output directory exists, create it if it doesn't
	if err := utils.MakeOutputDir(outputDir); err != nil {
		return "", fileMeta, err
	}

	// name the archive after the first input's absolute base, so "-c ." gives "<dir>.sq", not "..sq"
	fileName, err := filepath.Abs(filenameStrs[0])
	if err != nil {
		return "", fileMeta, fmt.Errorf(constants.FILE_STAT_ERROR, err)
	}
	ext := filepath.Ext(fileName)
	fileName = strings.TrimSuffix(fileName, ext)
	fileName = filepath.Base(fileName) + constants.COMPRESSED_FILE_EXT
	fileName = utils.InvalidateFileName(fileName, outputDir)

	compressedFileOutput, err := os.Create(fileName)
	if err != nil {
		return "", fileMeta, fmt.Errorf(constants.ERROR_COMPRESS, err)
	}

	// never leave a partial archive behind
	defer func() {
		compressedFileOutput.Close()
		if err != nil {
			os.Remove(fileName)
		}
	}()

	// Report initial progress
	if progressCallback != nil {
		progressCallback(0.0, "Starting compression...")
	}

	originalSize, err := ReadAndCompressFiles(filenameStrs, compressedFileOutput, algorithm, progressCallback)
	if err != nil {
		return "", fileMeta, err
	}

	compressedStat, err := compressedFileOutput.Stat()
	if err != nil {
		return "", fileMeta, fmt.Errorf(constants.FILE_STAT_ERROR, err)
	}

	fileMeta = utils.NewFilesRatio(originalSize, uint64(compressedStat.Size()))

	// Report completion
	if progressCallback != nil {
		progressCallback(1.0, "Compression completed")
	}

	return fileName, fileMeta, nil
}

// collectFiles expands the inputs (files or directories, walked recursively) into the
// regular files to archive. Entry names are relative to each input's parent directory,
// so "-c ../data" stores "data/...", never a path that escapes on extraction.
// The archive being written (exclude) is skipped when the output dir lies inside an input.
func collectFiles(filenameStrs []string, exclude os.FileInfo, progressCallback utils.ProgressCallback) (uint64, []utils.FileData, error) {
	fileDataArr := make([]utils.FileData, 0)
	originalSize := uint64(0)
	sources := make(map[string]string) // entry name -> input it came from

	for i, filenameStr := range filenameStrs {
		root, err := filepath.Abs(filenameStr)
		if err != nil {
			return 0, nil, fmt.Errorf(constants.FILE_STAT_ERROR, err)
		}
		base := filepath.Dir(root)

		err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				return nil
			}
			if !d.Type().IsRegular() {
				utils.ColorPrint(utils.YELLOW, "\nSkipping non-regular file (symlink/device): "+path+"\n")
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			if os.SameFile(info, exclude) {
				return nil
			}
			name, err := filepath.Rel(base, path)
			if err != nil {
				return err
			}
			name = filepath.ToSlash(name)
			if prev, dup := sources[name]; dup {
				return fmt.Errorf("'%s' and '%s' would both be stored as '%s'", prev, path, name)
			}
			sources[name] = path
			fileDataArr = append(fileDataArr, utils.FileData{
				Path: path,
				Name: name,
				Size: info.Size(),
			})
			originalSize += uint64(info.Size())
			return nil
		})
		if err != nil {
			return 0, nil, fmt.Errorf("failed to read '%s': %v", filenameStr, err)
		}

		if progressCallback != nil {
			utils.UpdateProgress(utils.ProgressInfo{
				TotalFiles:  len(filenameStrs),
				CurrentFile: i + 1,
				Message:     fmt.Sprintf("Collecting file information: %s", filepath.Base(filenameStr)),
			}, progressCallback)
		}
	}

	if len(fileDataArr) == 0 {
		return 0, nil, fmt.Errorf("no files to compress")
	}

	return originalSize, fileDataArr, nil
}

func ReadAndCompressFiles(filenameStrs []string, output *os.File, algorithm string, progressCallback utils.ProgressCallback) (uint64, error) {
	outputInfo, err := output.Stat()
	if err != nil {
		return 0, fmt.Errorf(constants.FILE_STAT_ERROR, err)
	}
	originalSize, fileDataArr, err := collectFiles(filenameStrs, outputInfo, progressCallback)
	if err != nil {
		return 0, err
	}

	if err := writeAlgorithm(output, algorithm); err != nil {
		return 0, err
	}

	switch utils.Algorithm(algorithm) {
	case utils.HUFFMAN:
		err = hfc.Zip(fileDataArr, output, progressCallback)
	case utils.LZMA:
		err = lzma.Zip(fileDataArr, output, progressCallback)
	default:
		return 0, fmt.Errorf("unsupported compression algorithm: %v", algorithm)
	}

	if err != nil {
		return 0, fmt.Errorf(constants.ERROR_COMPRESS, err)
	}

	return originalSize, nil
}

// writeAlgorithm writes the specified compression algorithm name to the provided writer.
// It first writes the length of the algorithm name as a single byte, followed by the algorithm name itself.
//
// Parameters:
//   - output: An io.Writer where the algorithm name will be written.
//   - algorithm: A string representing the name of the compression algorithm.
//
// Returns:
//   - error: An error if writing to the output fails, otherwise nil.
func writeAlgorithm(output io.Writer, algorithm string) error {
	// write the length of compression algorithm
	if err := binary.Write(output, binary.LittleEndian, uint8(len(algorithm))); err != nil {
		return fmt.Errorf(constants.FILE_WRITE_ERROR, err)
	}

	// write the compression algorithm
	if err := binary.Write(output, binary.LittleEndian, []byte(algorithm)); err != nil {
		return fmt.Errorf(constants.BUFFER_WRITE_ERROR, err)
	}

	return nil
}

// Decompress extracts files from a compressed archive.
func Decompress(compressedFilePath, outputDir string, progressCallback utils.ProgressCallback) ([]string, error) {
	outputFiles := make([]string, 0)
	// check if the compressed file exists
	if _, err := os.Stat(compressedFilePath); os.IsNotExist(err) {
		return nil, fmt.Errorf("compressed file '%s' does not exist", compressedFilePath)
	}

	// Report initial progress
	if progressCallback != nil {
		progressCallback(0.0, "Starting decompression...")
	}

	// decrypt the compressed file first
	compressedFile, err := os.Open(compressedFilePath)
	if err != nil {
		return outputFiles, fmt.Errorf(constants.FILE_OPEN_ERROR, err)
	}

	defer compressedFile.Close()

	// Read the compression algorithm
	reader := bufio.NewReader(compressedFile)
	algorithm, err := readAlgorithm(reader)
	if err != nil {
		return outputFiles, err
	}

	// Check if the compression algorithm is supported
	err = CheckCompressionAlgorithm(string(algorithm))
	if err != nil {
		return outputFiles, err
	}

	setOutputDir(&outputDir, compressedFilePath)

	// Check if the output directory exists
	if err := utils.MakeOutputDir(outputDir); err != nil {
		return nil, err
	}

	// Decompress the file
	fileNames, err := WriteAndDecompressFiles(reader, outputDir, algorithm, progressCallback)
	if err != nil {
		return outputFiles, err
	}

	// Report completion
	if progressCallback != nil {
		progressCallback(1.0, "Decompression completed")
	}

	return fileNames, nil
}

// WriteAndDecompressFiles reads a compressed file from the provided io.Reader,
// decompresses it using the specified algorithm, and writes the decompressed
// files to the given output directory.
func WriteAndDecompressFiles(compressedFile io.Reader, outputDir string, algorithm []byte, progressCallback utils.ProgressCallback) ([]string, error) {
	var fileNames []string
	var err error

	switch utils.Algorithm(algorithm) {
	case utils.HUFFMAN:
		// Decompress the file
		fileNames, err = hfc.Unzip(compressedFile, outputDir, progressCallback)
		if err != nil {
			return nil, fmt.Errorf(constants.ERROR_DECOMPRESS, err)
		}
	case utils.LZMA:
		// Decompress the file
		fileNames, err = lzma.Unzip(compressedFile, outputDir, progressCallback)
		if err != nil {
			return nil, fmt.Errorf(constants.ERROR_DECOMPRESS, err)
		}
	default:
		return nil, fmt.Errorf("unsupported compression algorithm: %v", algorithm)
	}

	return fileNames, err
}

// readAlgorithm reads the compression algorithm identifier from the provided
// compressed file reader. It first reads the length of the algorithm identifier
// and then reads the identifier itself.
//
// Parameters:
//
//	compressedFile (io.Reader): The reader from which the algorithm identifier
//	is to be read.
//
// Returns:
//
//	([]byte, error): A byte slice containing the algorithm identifier if successful,
//	or an error if there was a problem reading from the file.
func readAlgorithm(compressedFile io.Reader) ([]byte, error) {
	var algoLen uint8
	var err error

	// read the length of compression algorithm
	if err = binary.Read(compressedFile, binary.LittleEndian, &algoLen); err != nil {
		return nil, fmt.Errorf(constants.FILE_READ_ERROR, err)
	}

	// read the compression algorithm
	algo := make([]byte, algoLen)
	if err = binary.Read(compressedFile, binary.LittleEndian, &algo); err != nil {
		return nil, fmt.Errorf(constants.FILE_READ_ERROR, err)
	}

	return algo, nil
}

// setOutputDir sets the output directory to the directory of the first file if the output directory is not provided.
//
// Parameters:
//
//	outputDir - A pointer to the string representing the output directory. If the string is empty, it will be set to the directory of the first file.
//	firstFilename - The name of the first file, used to determine the default output directory if outputDir is empty.
func setOutputDir(outputDir *string, firstFilename string) {
	// Set default output directory if not provided
	if *outputDir == "" {
		*outputDir = filepath.Dir(firstFilename)
	}
}
