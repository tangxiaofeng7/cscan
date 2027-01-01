package common

import (
	"cscan/internal/scanner"
	"cscan/pkg/utils"
)

// IsIPAddress 判断是否为IP地址
func IsIPAddress(s string) bool {
	return utils.IsIPAddress(s)
}

// GetRootDomain 获取根域名
func GetRootDomain(domain string) string {
	return utils.GetRootDomain(domain)
}

// ValidateScanPorts 检查扫描配置中的端口范围
func ValidateScanPorts(config map[string]interface{}) error {
	portScan, _ := config["portscan"].(map[string]interface{})
	ports, _ := portScan["ports"].(string)
	return scanner.ValidatePorts(ports)
}
