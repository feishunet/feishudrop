package main

import (
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"gitlab.feishuwg.com/feishu/feishudrop/pkg/client"
)

func formatBytes(bytes float64) string {
	const unit = 1024
	if bytes < unit {
		return fmt.Sprintf("%.1f B", bytes)
	}
	div, exp := int64(unit), 0
	for n := bytes / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", bytes/float64(div), "KMGTPE"[exp])
}

func formatDuration(d time.Duration) string {
	if d < time.Second {
		return "< 1s"
	}
	if d < time.Minute {
		return fmt.Sprintf("%.0fs", d.Seconds())
	}
	if d < time.Hour {
		return fmt.Sprintf("%.0fm%.0fs", d.Minutes(), float64(d.Seconds())-(60*d.Minutes()))
	}
	return fmt.Sprintf("%.0fh%.0fm", d.Hours(), float64(d.Minutes())-(60*d.Hours()))
}

func drawProgressBar(percentage float64, width int) string {
	filled := int(percentage * float64(width) / 100)
	if filled > width {
		filled = width
	}
	bar := strings.Repeat("█", filled) + strings.Repeat("░", width-filled)
	return fmt.Sprintf("[%s] %.1f%%", bar, percentage)
}

func main() {
	if len(os.Args) < 2 {
		log.Fatal("Usage: go run progress_demo.go <file_path>")
	}

	filePath := os.Args[1]
	serverAddr := "http://127.0.0.1:8080"

	// 创建客户端
	c := client.NewClient("client_tasks.json")

	// 设置进度回调
	c.SetProgressCallback(func(info client.ProgressInfo) {
		// 清屏并移动到第一行
		fmt.Print("\033[2J\033[H")
		
		fmt.Printf("📁 文件: %s\n", info.FileName)
		fmt.Printf("📊 大小: %s\n", formatBytes(float64(info.FileSize)))
		fmt.Printf("⏱️  耗时: %s\n", formatDuration(info.ElapsedTime))
		fmt.Println()
		
		// 进度条
		fmt.Printf("🔄 %s\n", drawProgressBar(info.Percentage, 40))
		fmt.Printf("📈 已传输: %s / %s\n", 
			formatBytes(float64(info.Progress)), 
			formatBytes(float64(info.FileSize)))
		fmt.Println()
		
		// 速度信息
		fmt.Printf("⚡ 瞬时速度: %s/s\n", formatBytes(info.Speed))
		fmt.Printf("📊 平均速度: %s/s\n", formatBytes(info.AverageSpeed))
		fmt.Println()
		
		// 时间预估
		if info.RemainingTime > 0 {
			fmt.Printf("⏳ 剩余时间: %s (基于瞬时速度)\n", formatDuration(info.RemainingTime))
		}
		if info.ETA > 0 {
			fmt.Printf("🎯 预计完成: %s (基于平均速度)\n", formatDuration(info.ETA))
		}
		fmt.Println()
		
		// 分块信息
		fmt.Printf("🧩 分块进度: %d / %d 完成\n", info.ChunksUploaded, info.ChunksTotal)
		
		// 速度历史（简化显示）
		if len(info.SpeedHistory) > 0 {
			fmt.Printf("📊 速度趋势: ")
			for i, speed := range info.SpeedHistory {
				if i > 0 {
					fmt.Print(" → ")
				}
				fmt.Printf("%.1f", speed/1024/1024) // MB/s
			}
			fmt.Printf(" MB/s\n")
		}
		
		fmt.Printf("\n💡 任务ID: %s\n", info.TaskID)
	})

	fmt.Printf("🚀 开始上传文件: %s\n", filePath)
	fmt.Printf("🌐 服务器地址: %s\n", serverAddr)
	fmt.Println("=====================================")

	// 开始上传
	err := c.UploadFile(serverAddr, filePath)
	if err != nil {
		log.Fatalf("❌ 上传失败: %v", err)
	}

	fmt.Println("\n✅ 上传完成!")
}