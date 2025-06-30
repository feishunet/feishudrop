package mobile

import (
	"gitlab.feishuwg.com/feishu/feishudrop/pkg/client"
	"gitlab.feishuwg.com/feishu/feishudrop/pkg/server"
)

var globalDaemon *server.Server

// StartServer 启动文件传输服务器
// @param serverHost 主机
// @param serverPort 端口
// @param serverTaskStore 服务端任务存储路径
// @param serverUploadDir 上传文件存储路径
func StartServer(serverHost string, serverPort int, serverTaskStore string, serverUploadDir string) (err error) {
	globalDaemon, err = server.NewServer(serverHost, serverPort, serverTaskStore, serverUploadDir)
	if err != nil {
		return err
	}
	return globalDaemon.Start()
}

// UploadFile 上传文件
// @param clientTaskStore 客户端任务存储路径
// @param clientServerAddr 服务器地址
// @param clientFile 文件路径
func UploadFile(clientTaskStore string, clientServerAddr string, clientFile string) error {
	return client.NewClient(clientTaskStore).UploadFile(clientServerAddr, clientFile)
}

// main 函数是macos中必须的，否则会报错
func main() {}
