package main

import (
	"bytes"

	"github.com/ledongthuc/pdf"
)

func ReadPdf(filePath string) string {
	pdf.DebugOn = false
	f, r, err := pdf.Open(filePath)
	if err != nil {
		panic(err)
	}
	defer f.Close()

	var buf bytes.Buffer
	b, err := r.GetPlainText()
	if err != nil {
		panic(err)
	}
	buf.ReadFrom(b)
	content := buf.String()
	return content
}
