package cmd

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"gitlab.feishuwg.com/feishu/feishudrop/pkg/client"

	"github.com/spf13/cobra"
)

var (
	clientServerAddr string
	clientFile       string
	clientTaskStore  string
	enableProgress   bool
)

var clientCmd = &cobra.Command{
	Use:   "client",
	Short: "Start the file transfer client",
	RunE: func(cmd *cobra.Command, args []string) error {
		c := client.NewClient(clientTaskStore)
		
		// 创建上下文用于优雅关闭
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		
		// 设置信号处理
		sigChan := make(chan os.Signal, 1)
		signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)
		
		go func() {
			sig := <-sigChan
			fmt.Printf("\nReceived signal %v, gracefully shutting down...\n", sig)
			cancel()
		}()
		
		// 如果启用进度追踪，设置进度回调
		if enableProgress {
			c.SetProgressCallback(func(info client.ProgressInfo) {
				// 格式化显示进度信息
				fmt.Printf("\r[%s] %s: %.1f%% (%.2f MB/s) ETA: %v - %d/%d chunks", 
					info.TaskID[:8], 
					info.FileName,
					info.Percentage,
					info.Speed/(1024*1024), // 转换为 MB/s
					info.ETA.Round(time.Second),
					info.ChunksUploaded,
					info.ChunksTotal,
				)
				
				// 如果上传完成，换行
				if info.Percentage >= 100.0 {
					fmt.Println() // 换行
				}
			})
		}
		
		fileInfo, err := os.Stat(clientFile)
		if err != nil {
			return err
		}
		
		if fileInfo.IsDir() {
			return c.UploadDirectoryWithContext(ctx, clientServerAddr, clientFile)
		}
		return c.UploadFileWithContext(ctx, clientServerAddr, clientFile, fileInfo.Name())
	},
}

func init() {
	clientCmd.Flags().StringVarP(&clientServerAddr, "server", "s", "http://localhost:8080", "Server address")
	clientCmd.Flags().StringVarP(&clientFile, "file", "f", "", "File to upload")
	clientCmd.Flags().StringVar(&clientTaskStore, "task-store", "./client_tasks.json", "Path to store client tasks")
	clientCmd.Flags().BoolVarP(&enableProgress, "progress", "p", true, "Enable progress tracking display")
	clientCmd.MarkFlagRequired("file")
}
