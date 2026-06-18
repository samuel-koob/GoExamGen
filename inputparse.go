package main

import (
	"bytes"
	"fmt"

	"github.com/ledongthuc/pdf"
)

func ReadPdf(filePath string) string {
	content, err := ReadPdfE(filePath)
	if err != nil {
		panic(err)
	}
	return content
}

func ReadPdfE(filePath string) (string, error) {
	pdf.DebugOn = false
	f, r, err := pdf.Open(filePath)
	if err != nil {
		return "", fmt.Errorf("open PDF: %w", err)
	}
	defer f.Close()

	var buf bytes.Buffer
	b, err := r.GetPlainText()
	if err != nil {
		return "", fmt.Errorf("extract PDF text: %w", err)
	}
	buf.ReadFrom(b)
	content := buf.String()
	return content, nil
}
