package main

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"strconv"
	"time"
)

type configDocument struct {
	Outbounds []configOutbound `json:"outbounds"`
}

type configOutbound struct {
	Protocol string          `json:"protocol"`
	Settings json.RawMessage `json:"settings"`
}

type vnextSettings struct {
	VNext []struct {
		Address string `json:"address"`
		Port    int    `json:"port"`
	} `json:"vnext"`
}

type serverSettings struct {
	Servers []struct {
		Address string `json:"address"`
		Port    int    `json:"port"`
	} `json:"servers"`
}

func endpointFromConfig(configPath string) (string, error) {
	data, err := os.ReadFile(configPath)
	if err != nil {
		return "", err
	}

	var document configDocument
	if err := json.Unmarshal(data, &document); err != nil {
		return "", err
	}

	for _, outbound := range document.Outbounds {
		switch outbound.Protocol {
		case "vless", "vmess":
			var settings vnextSettings
			if err := json.Unmarshal(outbound.Settings, &settings); err != nil {
				return "", err
			}
			if len(settings.VNext) > 0 {
				return net.JoinHostPort(settings.VNext[0].Address, strconv.Itoa(settings.VNext[0].Port)), nil
			}

		case "trojan", "http", "socks", "shadowsocks":
			var settings serverSettings
			if err := json.Unmarshal(outbound.Settings, &settings); err != nil {
				return "", err
			}
			if len(settings.Servers) > 0 {
				return net.JoinHostPort(settings.Servers[0].Address, strconv.Itoa(settings.Servers[0].Port)), nil
			}
		}
	}

	return "", fmt.Errorf("配置中没有可测试的出站节点")
}

func pingConfig(configPath string) (time.Duration, error) {
	endpoint, err := endpointFromConfig(configPath)
	if err != nil {
		return 0, err
	}

	start := time.Now()
	conn, err := net.DialTimeout("tcp", endpoint, 10*time.Second)
	if err != nil {
		return 0, err
	}
	defer conn.Close()

	return time.Since(start), nil
}
