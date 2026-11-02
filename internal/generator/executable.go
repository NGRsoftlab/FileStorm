package generator

import (
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
)

const (
	peHeaderOffset = 0x80
	peHeaderSize   = 0x200
)

// GenerateExecutableFile creates a synthetic PE32+ executable fixture.
// It has valid MZ/PE headers and a small return instruction, while the rest
// of the requested size is filled with random data for load testing.
func (g *Generator) GenerateExecutableFile(filename string, sizeMB float64) error {
	if err := g.ensureOutputPath(); err != nil {
		return err
	}

	targetBytes := sizeMBToBytes(sizeMB)
	if targetBytes < peHeaderSize+1 {
		targetBytes = peHeaderSize + 1
	}

	file, err := os.Create(filepath.Join(g.getOutputPath(), filename))
	if err != nil {
		return err
	}
	defer file.Close()

	if _, err := file.Write(buildPEHeader()); err != nil {
		return fmt.Errorf("write PE header: %w", err)
	}
	if _, err := file.Write([]byte{0xC3}); err != nil {
		return fmt.Errorf("write executable entry point: %w", err)
	}

	remaining := targetBytes - peHeaderSize - 1
	buffer := make([]byte, 1024*1024)
	for remaining > 0 {
		if _, err := rand.Read(buffer); err != nil {
			return fmt.Errorf("generate executable payload: %w", err)
		}
		toWrite := int64(len(buffer))
		if toWrite > remaining {
			toWrite = remaining
		}
		if _, err := file.Write(buffer[:toWrite]); err != nil {
			return err
		}
		remaining -= toWrite
	}

	return g.finishFile(file)
}

func buildPEHeader() []byte {
	header := make([]byte, peHeaderSize)
	copy(header[0:], []byte{'M', 'Z'})
	binary.LittleEndian.PutUint32(header[0x3c:], peHeaderOffset)

	copy(header[peHeaderOffset:], []byte{'P', 'E', 0, 0})
	coff := peHeaderOffset + 4
	binary.LittleEndian.PutUint16(header[coff:], 0x8664)    // x86-64
	binary.LittleEndian.PutUint16(header[coff+2:], 1)       // sections
	binary.LittleEndian.PutUint16(header[coff+16:], 0xF0)   // optional header size
	binary.LittleEndian.PutUint16(header[coff+18:], 0x0022) // executable, large address aware

	optional := coff + 20
	binary.LittleEndian.PutUint16(header[optional:], 0x20B) // PE32+
	header[optional+2] = 1
	binary.LittleEndian.PutUint32(header[optional+4:], 0x200)
	binary.LittleEndian.PutUint32(header[optional+16:], 0x1000)
	binary.LittleEndian.PutUint32(header[optional+20:], 0x1000)
	binary.LittleEndian.PutUint64(header[optional+24:], 0x140000000)
	binary.LittleEndian.PutUint32(header[optional+32:], 0x1000)
	binary.LittleEndian.PutUint32(header[optional+36:], 0x200)
	binary.LittleEndian.PutUint16(header[optional+40:], 6)
	binary.LittleEndian.PutUint16(header[optional+48:], 6)
	binary.LittleEndian.PutUint32(header[optional+56:], 0x2000)
	binary.LittleEndian.PutUint32(header[optional+60:], peHeaderSize)
	binary.LittleEndian.PutUint16(header[optional+68:], 3) // console subsystem
	binary.LittleEndian.PutUint64(header[optional+72:], 0x100000)
	binary.LittleEndian.PutUint64(header[optional+80:], 0x1000)
	binary.LittleEndian.PutUint64(header[optional+88:], 0x100000)
	binary.LittleEndian.PutUint64(header[optional+96:], 0x1000)
	binary.LittleEndian.PutUint32(header[optional+108:], 16)

	section := optional + 0xF0
	copy(header[section:], []byte{'.', 't', 'e', 'x', 't', 0, 0, 0})
	binary.LittleEndian.PutUint32(header[section+8:], 1)
	binary.LittleEndian.PutUint32(header[section+12:], 0x1000)
	binary.LittleEndian.PutUint32(header[section+16:], 0x200)
	binary.LittleEndian.PutUint32(header[section+20:], peHeaderSize)
	binary.LittleEndian.PutUint32(header[section+36:], 0x60000020)
	header[peHeaderSize-1] = 0xC3 // ret, so the entry point is harmless

	return header
}
