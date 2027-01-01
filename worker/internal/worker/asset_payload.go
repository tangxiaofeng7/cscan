package worker

import "cscan/internal/scanner"

// cloneAssets 复制一批资产。入库在后台进行，扫描阶段会继续修改原对象，两者不能共享。
func cloneAssets(assets []*scanner.Asset) []*scanner.Asset {
	cloned := make([]*scanner.Asset, 0, len(assets))
	for _, asset := range assets {
		if asset != nil {
			cloned = append(cloned, cloneAsset(asset))
		}
	}
	return cloned
}

// withoutPayload 返回去掉响应头、正文、证书、截图和图标的资产副本。这些内容已随资产入库，指纹识别之后的阶段不再使用。
func withoutPayload(assets []*scanner.Asset) []*scanner.Asset {
	trimmed := make([]*scanner.Asset, 0, len(assets))
	for _, asset := range assets {
		if asset == nil {
			continue
		}
		copied := *asset
		copied.HttpHeader, copied.HttpBody, copied.Cert, copied.Screenshot, copied.IconData = "", "", "", "", nil
		trimmed = append(trimmed, &copied)
	}
	return trimmed
}
