package cmd

import (
	"fmt"
	"os"
	"text/tabwriter"
	"time"

	"gitlab.feishuwg.com/feishu/feishudrop/pkg/client"
	"gitlab.feishuwg.com/feishu/feishudrop/pkg/types"
	
	"github.com/spf13/cobra"
)

var (
	taskServerAddr string
	taskStore      string
	taskID         string
)

var taskCmd = &cobra.Command{
	Use:   "task",
	Short: "Manage upload tasks",
	Long:  `Manage upload tasks including pause, resume, list and cancel operations.`,
}

var listTasksCmd = &cobra.Command{
	Use:   "list",
	Short: "List all upload tasks",
	RunE: func(cmd *cobra.Command, args []string) error {
		c := client.NewClient(taskStore)
		c.LoadLocalTasks()
		
		tasks := c.GetLocalTasks(nil)
		if len(tasks) == 0 {
			fmt.Println("No tasks found.")
			return nil
		}
		
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "ID\tFILE\tSTATUS\tPROGRESS\tSIZE\tSTART TIME")
		
		for _, task := range tasks {
			percentage := float64(0)
			if task.FileSize > 0 {
				percentage = float64(task.Progress) / float64(task.FileSize) * 100
			}
			
			fmt.Fprintf(w, "%s\t%s\t%s\t%.1f%%\t%s\t%s\n",
				task.ID[:8],
				task.FileName,
				task.Status,
				percentage,
				formatBytes(task.FileSize),
				task.StartTime.Format("2006-01-02 15:04:05"),
			)
		}
		
		w.Flush()
		return nil
	},
}

var pauseTaskCmd = &cobra.Command{
	Use:   "pause [task-id]",
	Short: "Pause an upload task",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		c := client.NewClient(taskStore)
		c.LoadLocalTasks()
		
		taskID := args[0]
		if err := c.PauseUpload(taskID); err != nil {
			return fmt.Errorf("failed to pause task %s: %w", taskID, err)
		}
		
		c.SaveLocalTasks()
		fmt.Printf("Task %s has been paused\n", taskID)
		return nil
	},
}

var resumeTaskCmd = &cobra.Command{
	Use:   "resume [task-id]",
	Short: "Resume a paused upload task",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		c := client.NewClient(taskStore)
		c.LoadLocalTasks()
		
		taskID := args[0]
		if err := c.ResumeUploadByID(taskServerAddr, taskID); err != nil {
			return fmt.Errorf("failed to resume task %s: %w", taskID, err)
		}
		
		fmt.Printf("Task %s has been resumed\n", taskID)
		return nil
	},
}

var cancelTaskCmd = &cobra.Command{
	Use:   "cancel [task-id]",
	Short: "Cancel an upload task",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		c := client.NewClient(taskStore)
		c.LoadLocalTasks()
		
		taskID := args[0]
		
		// 先尝试从服务器取消任务
		if err := c.CancelTask(taskServerAddr, taskID); err != nil {
			fmt.Printf("Warning: failed to cancel task on server: %v\n", err)
		}
		
		// 更新本地任务状态
		for _, task := range c.GetLocalTasks(nil) {
			if task.ID == taskID {
				task.Status = types.StatusCancelled
				task.EndTime = time.Now()
				break
			}
		}
		
		c.SaveLocalTasks()
		fmt.Printf("Task %s has been cancelled\n", taskID)
		return nil
	},
}

// formatBytes 格式化字节数为可读格式
func formatBytes(bytes int64) string {
	const unit = 1024
	if bytes < unit {
		return fmt.Sprintf("%d B", bytes)
	}
	div, exp := int64(unit), 0
	for n := bytes / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(bytes)/float64(div), "KMGTPE"[exp])
}

func init() {
	// 添加任务管理子命令
	taskCmd.AddCommand(listTasksCmd)
	taskCmd.AddCommand(pauseTaskCmd)
	taskCmd.AddCommand(resumeTaskCmd)
	taskCmd.AddCommand(cancelTaskCmd)
	
	// 设置全局标志
	taskCmd.PersistentFlags().StringVarP(&taskServerAddr, "server", "s", "http://localhost:8080", "Server address")
	taskCmd.PersistentFlags().StringVar(&taskStore, "task-store", "./client_tasks.json", "Path to store client tasks")
	
	// 为resume命令标记server为必需
	resumeTaskCmd.MarkPersistentFlagRequired("server")
}