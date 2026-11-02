package generator

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"math/rand"
	"os"
	"path/filepath"
	"time"
)

const (
	defaultArchivePassword = "password"
	maxArchiveDepth        = 5
)

var zipCryptoTable = crc32.MakeTable(crc32.IEEE)

func (g *Generator) GenerateArchiveFile(filename string, sizeMB float64, depth int, password string) error {
	if err := g.ensureOutputPath(); err != nil {
		return err
	}

	if depth < 1 {
		depth = 1
	}
	if depth > maxArchiveDepth {
		depth = maxArchiveDepth
	}

	content, err := buildNestedArchive(sizeMB, depth, password)
	if err != nil {
		return err
	}

	filePath := filepath.Join(g.getOutputPath(), filename)
	if err := os.WriteFile(filePath, content, 0644); err != nil {
		return err
	}
	g.recordFile(int64(len(content)))
	return nil
}

func buildNestedArchive(sizeMB float64, depth int, password string) ([]byte, error) {
	targetBytes := sizeMBToBytes(sizeMB)
	if targetBytes < 1024 {
		targetBytes = 1024
	}

	payloadSize := targetBytes - int64(depth*512)
	if payloadSize < 1024 {
		payloadSize = 1024
	}

	rng := rand.New(rand.NewSource(time.Now().UnixNano()))
	content := make([]byte, payloadSize)
	if _, err := rng.Read(content); err != nil {
		return nil, err
	}

	var err error
	for level := depth; level >= 1; level-- {
		name := "payload.bin"
		if level < depth {
			name = fmt.Sprintf("archive_level_%d.zip", level+1)
		}

		if password != "" {
			content, err = createPasswordZip(name, content, password)
		} else {
			content, err = createPlainZip(name, content)
		}
		if err != nil {
			return nil, err
		}
	}

	return content, nil
}

func createPlainZip(entryName string, content []byte) ([]byte, error) {
	var buf bytes.Buffer
	writer := zip.NewWriter(&buf)

	header := &zip.FileHeader{
		Name:   entryName,
		Method: zip.Store,
	}
	header.SetModTime(time.Now())

	fileWriter, err := writer.CreateHeader(header)
	if err != nil {
		return nil, err
	}
	if _, err := fileWriter.Write(content); err != nil {
		return nil, err
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}

	return buf.Bytes(), nil
}

func createPasswordZip(entryName string, content []byte, password string) ([]byte, error) {
	crc := crc32.ChecksumIEEE(content)
	encryptedContent := encryptZipPayload(content, password, crc)
	compressedSize := uint32(len(encryptedContent))
	uncompressedSize := uint32(len(content))
	nameBytes := []byte(entryName)

	var buf bytes.Buffer
	localHeaderOffset := uint32(0)

	writeUint32(&buf, 0x04034b50)
	writeUint16(&buf, 20)
	writeUint16(&buf, 1)
	writeUint16(&buf, 0)
	writeUint16(&buf, 0)
	writeUint16(&buf, 0)
	writeUint32(&buf, crc)
	writeUint32(&buf, compressedSize)
	writeUint32(&buf, uncompressedSize)
	writeUint16(&buf, uint16(len(nameBytes)))
	writeUint16(&buf, 0)
	buf.Write(nameBytes)
	buf.Write(encryptedContent)

	centralDirectoryOffset := uint32(buf.Len())

	writeUint32(&buf, 0x02014b50)
	writeUint16(&buf, 20)
	writeUint16(&buf, 20)
	writeUint16(&buf, 1)
	writeUint16(&buf, 0)
	writeUint16(&buf, 0)
	writeUint16(&buf, 0)
	writeUint32(&buf, crc)
	writeUint32(&buf, compressedSize)
	writeUint32(&buf, uncompressedSize)
	writeUint16(&buf, uint16(len(nameBytes)))
	writeUint16(&buf, 0)
	writeUint16(&buf, 0)
	writeUint16(&buf, 0)
	writeUint16(&buf, 0)
	writeUint32(&buf, 0)
	writeUint32(&buf, localHeaderOffset)
	buf.Write(nameBytes)

	centralDirectorySize := uint32(buf.Len()) - centralDirectoryOffset

	writeUint32(&buf, 0x06054b50)
	writeUint16(&buf, 0)
	writeUint16(&buf, 0)
	writeUint16(&buf, 1)
	writeUint16(&buf, 1)
	writeUint32(&buf, centralDirectorySize)
	writeUint32(&buf, centralDirectoryOffset)
	writeUint16(&buf, 0)

	return buf.Bytes(), nil
}

type zipCrypto struct {
	key0 uint32
	key1 uint32
	key2 uint32
}

func newZipCrypto(password string) *zipCrypto {
	zc := &zipCrypto{
		key0: 0x12345678,
		key1: 0x23456789,
		key2: 0x34567890,
	}
	for i := 0; i < len(password); i++ {
		zc.updateKeys(password[i])
	}
	return zc
}

func (zc *zipCrypto) updateKeys(value byte) {
	zc.key0 = updateZipCryptoCRC(zc.key0, value)
	zc.key1 += zc.key0 & 0xff
	zc.key1 = zc.key1*134775813 + 1
	zc.key2 = updateZipCryptoCRC(zc.key2, byte(zc.key1>>24))
}

func (zc *zipCrypto) encryptByte(value byte) byte {
	temp := zc.key2 | 2
	encrypted := value ^ byte((temp*(temp^1))>>8)
	zc.updateKeys(value)
	return encrypted
}

func encryptZipPayload(content []byte, password string, crc uint32) []byte {
	if password == "" {
		password = defaultArchivePassword
	}

	zc := newZipCrypto(password)
	headerRNG := rand.New(rand.NewSource(time.Now().UnixNano() ^ int64(crc)))
	header := make([]byte, 12)
	for i := 0; i < 11; i++ {
		header[i] = byte(headerRNG.Intn(256))
	}
	header[11] = byte(crc >> 24)

	encrypted := make([]byte, 0, len(content)+len(header))
	for _, value := range header {
		encrypted = append(encrypted, zc.encryptByte(value))
	}
	for _, value := range content {
		encrypted = append(encrypted, zc.encryptByte(value))
	}

	return encrypted
}

func updateZipCryptoCRC(crc uint32, value byte) uint32 {
	return zipCryptoTable[(crc^uint32(value))&0xff] ^ (crc >> 8)
}

func writeUint16(buf *bytes.Buffer, value uint16) {
	_ = binary.Write(buf, binary.LittleEndian, value)
}

func writeUint32(buf *bytes.Buffer, value uint32) {
	_ = binary.Write(buf, binary.LittleEndian, value)
}
