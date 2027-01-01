package logic

import (
	"bytes"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/xuri/excelize/v2"
)

func TestReportTextRoundTrip(t *testing.T) {
	book := excelize.NewFile()
	defer book.Close()
	values := []any{"_x0041_literal", "_x005F_x0008_", "中_x00e9__x0001_文", "A & <B>", "😀"}
	require.NoError(t, writeReportRow(book, "Sheet1", 1, values))
	buf, err := book.WriteToBuffer()
	require.NoError(t, err)
	reopened, err := excelize.OpenReader(bytes.NewReader(buf.Bytes()))
	require.NoError(t, err)
	defer reopened.Close()
	for i, want := range values {
		cell, err := excelize.CoordinatesToCellName(i+1, 1)
		require.NoError(t, err)
		got, err := reopened.GetCellValue("Sheet1", cell)
		require.NoError(t, err)
		require.Equal(t, want, got)
	}
}

func TestReportRejectsOversizedUTF16Text(t *testing.T) {
	book := excelize.NewFile()
	defer book.Close()
	for _, text := range []string{strings.Repeat("😀", 16384), strings.Repeat("a", 32760) + "_x0041_"} {
		err := writeReportRow(book, "Sheet1", 1, []any{text})
		require.Error(t, err)
		code, _ := ReportErrorStatus(err)
		require.Equal(t, 422, code)
	}
}
