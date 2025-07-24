package cmd

import (
	"gitlab.feishuwg.com/feishu/feishudrop/pkg/client"
	"fmt"
	"time"

	"os"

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
			return c.UploadDirectory(clientServerAddr, clientFile)
		}
		return c.UploadFile(clientServerAddr, clientFile)
	},
}

func init() {
	clientCmd.Flags().StringVarP(&clientServerAddr, "server", "s", "http://localhost:8080", "Server address")
	clientCmd.Flags().StringVarP(&clientFile, "file", "f", "", "File to upload")
	clientCmd.Flags().StringVar(&clientTaskStore, "task-store", "./client_tasks.json", "Path to store client tasks")
	clientCmd.Flags().BoolVarP(&enableProgress, "progress", "p", true, "Enable progress tracking display")
	clientCmd.MarkFlagRequired("file")
}
