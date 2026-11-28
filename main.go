package main

import (
	"file-compressor/compressor"
	"file-compressor/constants"
	"file-compressor/encryption"
	"file-compressor/utils"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var lastProgress time.Time

func progressCallback(progress float64, message string) {
	// algorithms report per byte; redrawing that often makes the terminal the bottleneck
	if progress < 1 && time.Since(lastProgress) < 100*time.Millisecond {
		return
	}
	lastProgress = time.Now()
	// Clear the current line and print new progress
	utils.ColorPrint(utils.YELLOW, fmt.Sprintf("\r\033[KProgress: %d%% - %s", int(progress*100), message))
}

func handleDecompress(fileName, outputDir, password string) error {
	encryptedFile, err := os.Open(fileName)
	if err != nil {
		return fmt.Errorf(constants.FILE_OPEN_ERROR, err)
	}
	defer encryptedFile.Close()

	// decrypted (plaintext) stage file, removed on every path
	decryptedFile, err := os.CreateTemp(filepath.Dir(fileName), ".sq-*.tmp")
	if err != nil {
		return fmt.Errorf(constants.FILE_CREATE_ERROR, err)
	}
	defer os.Remove(decryptedFile.Name())

	err = encryption.DecryptStream(encryptedFile, decryptedFile, password)
	if cerr := decryptedFile.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf(constants.FAILED_TO_DECRYPT, err)
	}

	paths, err := compressor.Decompress(decryptedFile.Name(), outputDir, progressCallback)
	if err != nil {
		return err
	}

	// Print newline after progress bar
	utils.ColorPrint(utils.YELLOW, "\n\n")

	for _, path := range paths {
		utils.ColorPrint(utils.GREEN, "Output file: "+path+"\n")
	}
	return nil
}

func handleCompress(fileNames []string, outputDir, password, algorithm string) error {
	outputPath, fileMeta, err := compressor.Compress(fileNames, outputDir, algorithm, progressCallback)
	if err != nil {
		return err
	}
	// intermediate unencrypted archive, removed on every path
	defer os.Remove(outputPath)

	// Print newline after progress bar
	utils.ColorPrint(utils.YELLOW, "\n\n")

	fileMeta.PrintFileInfo()
	fileMeta.PrintCompressionRatio()

	compressedFile, err := os.Open(outputPath)
	if err != nil {
		return fmt.Errorf(constants.FILE_OPEN_ERROR, err)
	}
	defer compressedFile.Close()

	finalFileName := utils.InvalidateFileName(strings.TrimSuffix(outputPath, filepath.Ext(outputPath))+".sq", "")

	finalFile, err := os.Create(finalFileName)
	if err != nil {
		return fmt.Errorf(constants.FILE_CREATE_ERROR, err)
	}

	err = encryption.EncryptStream(compressedFile, finalFile, password)
	if cerr := finalFile.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(finalFileName)
		return fmt.Errorf(constants.FAILED_TO_ENCRYPT, err)
	}

	utils.ColorPrint(utils.GREEN, "Output file: "+finalFileName+"\n")
	return nil
}

func main() {
	startTime := time.Now()

	//cli arguments
	filenameStrs, outputDir, password, mode, algorithm := utils.ParseCLI()

	var err error
	if mode == utils.DECOMPRESS {
		err = handleDecompress(filenameStrs[0], outputDir, password)
	} else {
		err = handleCompress(filenameStrs, outputDir, password, algorithm)
	}
	if err != nil {
		utils.ColorPrint(utils.RED, "\n"+err.Error()+"\n")
		os.Exit(1)
	}

	utils.ColorPrint(utils.GREEN, "Time taken: "+utils.TimeTrack(startTime, time.Now())+"\n")
}
