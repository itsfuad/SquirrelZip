# SquirrelZip

SquirrelZip is a powerful command-line file compression and encryption tool written in Go. It provides secure file compression with optional password protection.

## Features

- File compression with multiple algorithm support
- Password-based encryption (AES-256-GCM, PBKDF2-SHA256 key derivation, tamper/truncation detection)
- Cross-platform support (Windows, Linux, macOS)
- Command-line interface
- Progress tracking and compression ratio reporting
- Safe extraction: entries can't escape the output directory, existing files are never overwritten

# Supported Algorithms
- `huffman` (default): byte-level Huffman coding. Good on text, ~no gain on already-compressed data.
- `lzma`: a simple LZ77 variant (not real LZMA). Can make incompressible data (images, zips) larger.

## Installation

### Pre-built Binaries

You can download pre-built binaries for your platform from the [Releases](https://github.com/itsfuad/SquirrelZip/releases) page.

### Building from Source

1. Ensure you have Go 1.24 or later installed
2. Clone the repository:
   ```bash
   git clone https://github.com/itsfuad/SquirrelZip.git
   cd SquirrelZip
   ```
3. Build the project:
   ```bash
   go build
   ```

## Usage

### Compressing Files

```bash
SquirrelZip -c [files or dirs...] -o [output_dir] -p [password] -a [algorithm]
```

Options:
- `-c`: Input files or directories (directories are included recursively, keeping their structure)
- `-o`: Output directory (optional, defaults to the first input's directory)
- `-p`: Password for encryption (optional)
- `-a`: Compression algorithm (optional, defaults to "huffman")

The archive is named after the first input, e.g. `-c photos` creates `photos.sq`.

### Decompressing Files

```bash
SquirrelZip -d [file] -o [output_dir] -p [password]
```

Options:
- `-d`: Input file to decompress
- `-o`: Output directory (optional)
- `-p`: Password for decryption (required if file was encrypted)

Extraction stops with an error rather than overwrite an existing file; pick an empty `-o` directory.

### Additional Options
- `-v`: Print version
- `-h`: Print help

## Development

### Project Structure

```
SquirrelZip/
├── compressor/     # Compression algorithms
├── encryption/     # Encryption/decryption logic
├── utils/         # Utility functions
├── constants/     # Constants and messages
├── main.go        # Main application entry
└── test_files/    # Test files
```

### Building

```bash
# Windows
build.bat

# Linux/macOS
go build
```

### Testing

```bash
# Windows
test.bat
testRun.bat
testRunNopass.bat

# Linux/macOS
go test ./...
```

## License

This project is licensed under the terms specified in the LICENSE file.

## Contributing

1. Fork the repository
2. Create your feature branch (`git checkout -b feature/amazing-feature`)
3. Commit your changes (`git commit -m 'Add some amazing feature'`)
4. Push to the branch (`git push origin feature/amazing-feature`)
5. Open a Pull Request

## Acknowledgments

- Built with Go
- Uses standard library compression algorithms
- Implements secure encryption for file protection
