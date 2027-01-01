package logic

import (
	"testing"

	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"github.com/xuri/excelize/v2"
)

func TestWriteReportTaskStatus(t *testing.T) {
	for _, status := range []string{model.TaskStatusPartial, model.TaskStatusSuccess, model.TaskStatusFailure} {
		t.Run(status, func(t *testing.T) {
			f := excelize.NewFile()
			defer f.Close()
			require.NoError(t, f.SetSheetName("Sheet1", "概览"))
			require.NoError(t, writeReportTaskStatus(f, status))
			code, err := f.GetCellValue("概览", "B5")
			require.NoError(t, err)
			require.Equal(t, status, code)
			note, err := f.GetCellValue("概览", "C5")
			require.NoError(t, err)
			if status == model.TaskStatusPartial {
				require.Contains(t, note, "部分完成")
				require.Contains(t, note, "结果不完整")
			} else {
				require.Empty(t, note)
			}
		})
	}
}
