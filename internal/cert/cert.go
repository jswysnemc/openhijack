package cert

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const (
	CACommonName    = "OpenHijack_CA"
	DefaultDomain   = "api.openai.com"
	caValidityYears = 100
	srvValidityDays = 365
	rsaKeyBits      = 2048
)

// CertManager 管理本地自签名 CA 与按劫持域名签发的服务器 TLS 证书。
type CertManager struct {
	caDir  string
	domain string
}

// NewCertManager 创建默认域名 (api.openai.com) 的证书管理器。
// 传参：dataDir 为数据目录根路径。
// 返回：CertManager 指针。
func NewCertManager(dataDir string) *CertManager {
	return NewCertManagerWithDomain(dataDir, DefaultDomain)
}

// NewCertManagerWithDomain 创建面向指定劫持域名的证书管理器。
// 传参：dataDir 为数据目录根路径，domain 为待签发服务器证书的域名。
// 返回：CertManager 指针。
func NewCertManagerWithDomain(dataDir string, domain string) *CertManager {
	d := strings.TrimSpace(domain)
	if d == "" {
		d = DefaultDomain
	}
	return &CertManager{
		caDir:  filepath.Join(dataDir, "ca"),
		domain: d,
	}
}

// Domain 返回当前服务器证书签发的目标域名。
// 返回：域名字符串。
func (cm *CertManager) Domain() string {
	if strings.TrimSpace(cm.domain) == "" {
		return DefaultDomain
	}
	return cm.domain
}

func (cm *CertManager) CACertFile() string  { return filepath.Join(cm.caDir, "ca.crt") }
func (cm *CertManager) CAKeyFile() string   { return filepath.Join(cm.caDir, "ca.key") }
func (cm *CertManager) SrvCertFile() string { return filepath.Join(cm.caDir, cm.Domain()+".crt") }
func (cm *CertManager) SrvKeyFile() string  { return filepath.Join(cm.caDir, cm.Domain()+".key") }
func (cm *CertManager) CADir() string       { return cm.caDir }

func (cm *CertManager) ensureCADir() error {
	return os.MkdirAll(cm.caDir, 0755)
}

func (cm *CertManager) HasCA() bool {
	_, err1 := os.Stat(cm.CACertFile())
	_, err2 := os.Stat(cm.CAKeyFile())
	return err1 == nil && err2 == nil
}

// HasServerCert 检查当前目标域名对应的服务器证书与私钥是否已就绪且 SAN 匹配。
// 返回：可用返回 true，否则返回 false。
func (cm *CertManager) HasServerCert() bool {
	certBytes, err1 := os.ReadFile(cm.SrvCertFile())
	_, err2 := os.Stat(cm.SrvKeyFile())
	if err1 != nil || err2 != nil {
		return false
	}

	block, _ := pem.Decode(certBytes)
	if block == nil {
		return false
	}
	parsed, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return false
	}

	target := cm.Domain()
	for _, dns := range parsed.DNSNames {
		if strings.EqualFold(dns, target) {
			return true
		}
	}
	return false
}

func (cm *CertManager) GenerateCA(logf func(string, ...interface{})) error {
	if err := cm.ensureCADir(); err != nil {
		return fmt.Errorf("创建 CA 目录失败: %w", err)
	}

	key, err := rsa.GenerateKey(rand.Reader, rsaKeyBits)
	if err != nil {
		return fmt.Errorf("生成 CA 私钥失败: %w", err)
	}

	serialNumber, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return fmt.Errorf("生成序列号失败: %w", err)
	}

	tmpl := &x509.Certificate{
		SerialNumber: serialNumber,
		Subject: pkix.Name{
			CommonName:   CACommonName,
			Organization: []string{"OpenHijack"},
		},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().AddDate(caValidityYears, 0, 0),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLen:            3,
	}

	certDER, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return fmt.Errorf("创建 CA 证书失败: %w", err)
	}

	if err := writePEM(cm.CAKeyFile(), "RSA PRIVATE KEY", x509.MarshalPKCS1PrivateKey(key)); err != nil {
		return fmt.Errorf("写入 CA 私钥失败: %w", err)
	}
	logf("CA 私钥生成成功: %s", cm.CAKeyFile())

	if err := writePEM(cm.CACertFile(), "CERTIFICATE", certDER); err != nil {
		return fmt.Errorf("写入 CA 证书失败: %w", err)
	}
	logf("CA 证书生成成功: %s", cm.CACertFile())

	return nil
}

// GenerateServerCert 使用本地 CA 为当前配置的劫持域名签发服务器 TLS 证书。
// 传参：logf 为日志打印回调。
// 返回：签发过程中的错误，成功返回 nil。
func (cm *CertManager) GenerateServerCert(logf func(string, ...interface{})) error {
	if !cm.HasCA() {
		return fmt.Errorf("CA 证书不存在，请先生成 CA")
	}

	caCertPEM, err := os.ReadFile(cm.CACertFile())
	if err != nil {
		return fmt.Errorf("读取 CA 证书失败: %w", err)
	}
	caKeyPEM, err := os.ReadFile(cm.CAKeyFile())
	if err != nil {
		return fmt.Errorf("读取 CA 私钥失败: %w", err)
	}

	caCertBlock, _ := pem.Decode(caCertPEM)
	if caCertBlock == nil {
		return fmt.Errorf("解析 CA 证书 PEM 失败")
	}
	caCert, err := x509.ParseCertificate(caCertBlock.Bytes)
	if err != nil {
		return fmt.Errorf("解析 CA 证书失败: %w", err)
	}

	caKeyBlock, _ := pem.Decode(caKeyPEM)
	if caKeyBlock == nil {
		return fmt.Errorf("解析 CA 私钥 PEM 失败")
	}
	caKey, err := x509.ParsePKCS1PrivateKey(caKeyBlock.Bytes)
	if err != nil {
		return fmt.Errorf("解析 CA 私钥失败: %w", err)
	}

	srvKey, err := rsa.GenerateKey(rand.Reader, rsaKeyBits)
	if err != nil {
		return fmt.Errorf("生成服务器私钥失败: %w", err)
	}

	serialNumber, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return fmt.Errorf("生成序列号失败: %w", err)
	}

	domain := cm.Domain()
	srvTmpl := &x509.Certificate{
		SerialNumber: serialNumber,
		Subject: pkix.Name{
			Country:            []string{"CN"},
			Province:           []string{"Zhejiang"},
			Locality:           []string{"Hangzhou"},
			Organization:       []string{"OpenHijack"},
			OrganizationalUnit: []string{"OpenHijack"},
			CommonName:         domain,
		},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().AddDate(0, 0, srvValidityDays),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  false,
		DNSNames:              []string{domain},
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")},
	}

	srvCertDER, err := x509.CreateCertificate(rand.Reader, srvTmpl, caCert, &srvKey.PublicKey, caKey)
	if err != nil {
		return fmt.Errorf("签发服务器证书失败: %w", err)
	}

	if err := writePEM(cm.SrvKeyFile(), "RSA PRIVATE KEY", x509.MarshalPKCS1PrivateKey(srvKey)); err != nil {
		return fmt.Errorf("写入服务器私钥失败: %w", err)
	}
	logf("【系统环境】【证书管理】服务器私钥生成成功: %s", cm.SrvKeyFile())

	if err := writePEM(cm.SrvCertFile(), "CERTIFICATE", srvCertDER); err != nil {
		return fmt.Errorf("写入服务器证书失败: %w", err)
	}
	logf("【系统环境】【证书管理】服务器证书签发成功 (domain=%s): %s", domain, cm.SrvCertFile())

	return nil
}

func (cm *CertManager) TLSCert() (tlsCertFile, tlsKeyFile string) {
	return cm.SrvCertFile(), cm.SrvKeyFile()
}

// RemoveLocalArtifacts 清除 CA 目录下的全部证书与私钥文件及空目录。
// 传参：logf 为日志打印回调。
// 返回：清理过程中发生的汇总错误。
func (cm *CertManager) RemoveLocalArtifacts(logf func(string, ...interface{})) error {
	var errs []error
	entries, err := os.ReadDir(cm.CADir())
	if err != nil {
		if !os.IsNotExist(err) {
			return fmt.Errorf("读取 CA 目录失败: %w", err)
		}
		return nil
	}

	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !strings.HasSuffix(name, ".crt") && !strings.HasSuffix(name, ".key") {
			continue
		}
		fullPath := filepath.Join(cm.CADir(), name)
		if err := os.Remove(fullPath); err != nil && !os.IsNotExist(err) {
			errs = append(errs, fmt.Errorf("移除 %s 失败: %w", fullPath, err))
			continue
		}
		logf("已移除本地文件: %s", fullPath)
	}

	if err := os.Remove(cm.CADir()); err != nil {
		if !os.IsNotExist(err) && !errors.Is(err, syscall.ENOTEMPTY) {
			errs = append(errs, fmt.Errorf("移除 CA 目录失败: %w", err))
		}
	} else {
		logf("已移除 CA 目录: %s", cm.CADir())
	}

	return errors.Join(errs...)
}

func writePEM(path, pemType string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	return pem.Encode(f, &pem.Block{Type: pemType, Bytes: data})
}
