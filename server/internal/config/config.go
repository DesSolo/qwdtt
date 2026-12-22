package config

import (
	"flag"
	"fmt"
	"os"
	"strings"
)

type Config struct {
	Listen        string
	ListenDirect  string
	ListenRaw     string
	AdminListen   string
	AdminCert     string
	AdminKey      string
	WGPort        int
	BalanceWG     bool
	ManageNetwork bool
	ConfigDir     string
	MainPass      string
	AdminID       string
	BotToken      string
	DNS           string
	AdminToken    string
}

func Parse(fs *flag.FlagSet, args []string) (Config, error) {
	var cfg Config
	var adminTokenFile, mainPassFile, botTokenFile string
	fs.StringVar(&cfg.Listen, "listen", "0.0.0.0:56000", "DTLS адрес")
	fs.StringVar(&cfg.ListenDirect, "listen-direct", "", "адрес для клиентов без DTLS (RTP-obfs AEAD напрямую); пусто = выключено")
	fs.StringVar(&cfg.ListenRaw, "listen-raw", "", "адрес для raw-IP клиентов без WireGuard (свой TUN/NAT); пусто = выключено")
	fs.StringVar(&cfg.AdminListen, "admin-listen", "", "HTTPS адрес панели и Admin API; пусто = выключено")
	fs.StringVar(&adminTokenFile, "admin-token-file", "", "файл токена admin API")
	fs.StringVar(&cfg.AdminCert, "admin-cert", "", "TLS сертификат admin API")
	fs.StringVar(&cfg.AdminKey, "admin-key", "", "TLS ключ admin API")
	fs.IntVar(&cfg.WGPort, "wg-port", 56001, "WireGuard UDP порт")
	fs.BoolVar(&cfg.BalanceWG, "wg-balance", false, "экспериментальное распределение ответов WG между соединениями устройства")
	fs.BoolVar(&cfg.ManageNetwork, "manage-network", true, "настраивать IP forwarding, NAT, правила FORWARD и сетевые sysctl")
	fs.StringVar(&cfg.ConfigDir, "config-dir", "/etc/wdtt", "директория конфигурации")
	fs.StringVar(&cfg.MainPass, "password", "", "пароль владельца")
	fs.StringVar(&mainPassFile, "password-file", "", "файл пароля владельца")
	fs.StringVar(&cfg.AdminID, "admin", "", "Telegram Admin ID")
	fs.StringVar(&cfg.BotToken, "bot-token", "", "Telegram Bot Token")
	fs.StringVar(&botTokenFile, "bot-token-file", "", "файл Telegram Bot Token")
	fs.StringVar(&cfg.DNS, "dns", "8.8.8.8", "DNS серверы для клиентов")

	if err := fs.Parse(args); err != nil {
		return Config{}, err
	}
	var err error
	cfg.MainPass, err = loadOptionalSecret(cfg.MainPass, mainPassFile)
	if err != nil {
		return Config{}, fmt.Errorf("пароль владельца: %w", err)
	}
	cfg.BotToken, err = loadOptionalSecret(cfg.BotToken, botTokenFile)
	if err != nil {
		return Config{}, fmt.Errorf("Telegram Bot Token: %w", err)
	}
	if cfg.AdminListen != "" {
		if cfg.AdminCert == "" || cfg.AdminKey == "" || adminTokenFile == "" {
			return Config{}, fmt.Errorf("нужны -admin-cert, -admin-key и -admin-token-file")
		}
		cfg.AdminToken, err = loadOptionalSecret("", adminTokenFile)
		if err != nil {
			return Config{}, fmt.Errorf("токен панели: %w", err)
		}
	}
	return cfg, nil
}

func loadOptionalSecret(value, path string) (string, error) {
	if path == "" {
		return value, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	secret := strings.TrimSpace(string(data))
	if secret == "" {
		return "", fmt.Errorf("пустой файл %s", path)
	}
	return secret, nil
}
