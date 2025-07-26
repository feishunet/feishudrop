package cmd

import (
	"gitlab.feishuwg.com/feishu/feishudrop/pkg/server"

	"github.com/spf13/cobra"
)

var (
	serverPort      int
	serverHost      string
	serverTaskStore string
	serverUploadDir string
)

var serverCmd = &cobra.Command{
	Use:   "server",
	Short: "Start the file transfer server",
	RunE: func(cmd *cobra.Command, args []string) error {
		s, err := server.NewServer(serverHost, serverPort, serverTaskStore, serverUploadDir)
		if err != nil {
			return err
		}
		return s.Start()
	},
}

func init() {
	serverCmd.Flags().IntVarP(&serverPort, "port", "p", 9091, "Server port")
	serverCmd.Flags().StringVarP(&serverHost, "host", "H", "0.0.0.0", "Server host")
	serverCmd.Flags().StringVar(&serverTaskStore, "task-store", "./server_tasks.json", "Path to store server tasks")
	serverCmd.Flags().StringVar(&serverUploadDir, "upload-dir", "./uploads", "Directory to store uploaded files")
}
