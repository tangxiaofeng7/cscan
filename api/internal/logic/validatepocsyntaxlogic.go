package logic

import (
	"context"
	"errors"
	"io"
	"os/exec"
	"strings"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/scanner"

	"github.com/zeromicro/go-zero/core/logx"
	"gopkg.in/yaml.v3"
)

type ValidatePocSyntaxLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewValidatePocSyntaxLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ValidatePocSyntaxLogic {
	return &ValidatePocSyntaxLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// Check the input envelope locally. A readable document alone cannot establish
// that validation succeeded. Never expose input, local file names or tool output.
func templateDocumentFailure(content string) *types.BaseResp {
	if strings.TrimSpace(content) == "" {
		return &types.BaseResp{Code: 400, Msg: "POC内容不能为空"}
	}
	decoder := yaml.NewDecoder(strings.NewReader(content))
	var doc yaml.Node
	if decoder.Decode(&doc) != nil || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode ||
		decoder.Decode(&doc) != io.EOF {
		return &types.BaseResp{Code: 400, Msg: "内容必须是单个 YAML 对象"}
	}
	return nil
}

func templateValidationFailure(ctx context.Context, content string) *types.BaseResp {
	if failure := templateDocumentFailure(content); failure != nil {
		return failure
	}
	err := ctx.Err()
	if err == nil {
		err = scanner.ValidatePocTemplateContext(ctx, content)
		if ctx.Err() != nil {
			err = ctx.Err()
		}
	}
	switch {
	case err == nil:
		return nil
	case errors.Is(err, exec.ErrNotFound):
		return &types.BaseResp{Code: 503, Msg: "校验工具不可用"}
	case errors.Is(err, context.DeadlineExceeded):
		return &types.BaseResp{Code: 504, Msg: "校验超时"}
	case errors.Is(err, context.Canceled):
		return &types.BaseResp{Code: 499, Msg: "校验已取消"}
	default:
		return &types.BaseResp{Code: 500, Msg: "无法确认校验结果"}
	}
}

// ValidatePocSyntax 验证POC语法
func (l *ValidatePocSyntaxLogic) ValidatePocSyntax(req *types.ValidatePocSyntaxReq) (*types.ValidatePocSyntaxResp, error) {
	if issue := templateValidationFailure(l.ctx, req.Content); issue != nil {
		return &types.ValidatePocSyntaxResp{Code: issue.Code, Msg: issue.Msg, Error: issue.Msg}, nil
	}
	return &types.ValidatePocSyntaxResp{
		Code:  0,
		Msg:   "验证通过",
		Valid: true,
		Error: "",
	}, nil
}
