package feishudrop

import (
	"gitlab.feishuwg.com/feishu/feishudrop/pkg/client"
	"gitlab.feishuwg.com/feishu/feishudrop/pkg/server"
)

type Manager struct {
	Client *client.Client
	Server *server.Server // 你可以根据 server 的实际结构调整
}

// ManagerConfig 用于统一配置
// 可根据需要扩展
type ManagerConfig struct {
	ClientTaskStorePath string
	ServerTaskStorePath string
	ServerUploadDir     string
	ServerHost          string
	ServerPort          int
}

// NewManager 创建统一管理器
func NewManager(cfg ManagerConfig) *Manager {
	s, err := server.NewServer(cfg.ServerHost, cfg.ServerPort, cfg.ServerTaskStorePath, cfg.ServerUploadDir)
	if err != nil {
		panic(err)
	}
	return &Manager{
		Client: client.NewClient(cfg.ClientTaskStorePath),
		Server: s,
	}
}
