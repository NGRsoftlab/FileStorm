package generator

import (
	"bytes"
	"fmt"
	"io"
)

// validPDFLayout returns a valid PDF prefix/suffix and the size of a stream
// between them. The stream is filled with PDF comments, so it remains valid
// while allowing the generated file to reach the requested size.
func validPDFLayout(targetBytes int64) (prefix, suffix []byte, payloadSize int64) {
	payloadSize = 0
	for {
		prefix, suffix = buildPDFParts(payloadSize)
		total := int64(len(prefix)+len(suffix)) + payloadSize
		if total >= targetBytes {
			return prefix, suffix, payloadSize
		}
		payloadSize += targetBytes - total
	}
}

func buildPDFParts(payloadSize int64) (prefix, suffix []byte) {
	header := []byte("%PDF-1.4\n%\xE2\xE3\xCF\xD3\n")
	var objects bytes.Buffer
	offsets := make([]int64, 5)

	offsets[1] = int64(len(header) + objects.Len())
	objects.WriteString("1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n")
	offsets[2] = int64(len(header) + objects.Len())
	objects.WriteString("2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n")
	offsets[3] = int64(len(header) + objects.Len())
	objects.WriteString("3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << >> >>\nendobj\n")
	offsets[4] = int64(len(header) + objects.Len())
	fmt.Fprintf(&objects, "4 0 obj\n<< /Length %d >>\nstream\n", payloadSize)

	prefix = append(append([]byte{}, header...), objects.Bytes()...)
	endStream := []byte("\nendstream\nendobj\n")
	xrefOffset := int64(len(prefix)) + payloadSize + int64(len(endStream))

	var tail bytes.Buffer
	tail.Write(endStream)
	tail.WriteString("xref\n0 5\n")
	tail.WriteString("0000000000 65535 f \n")
	for i := 1; i < len(offsets); i++ {
		fmt.Fprintf(&tail, "%010d 00000 n \n", offsets[i])
	}
	fmt.Fprintf(&tail, "trailer\n<< /Size 5 /Root 1 0 R >>\nstartxref\n%d\n", xrefOffset)
	tail.WriteString("%%EOF\n")
	return prefix, tail.Bytes()
}

func writePDFPayload(w io.Writer, size int64) error {
	const pattern = "% file-generator validation-safe payload\n"
	buffer := []byte(pattern)
	for size > 0 {
		toWrite := int64(len(buffer))
		if toWrite > size {
			toWrite = size
		}
		if _, err := w.Write(buffer[:toWrite]); err != nil {
			return err
		}
		size -= toWrite
	}
	return nil
}
