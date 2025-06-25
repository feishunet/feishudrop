package cmd

import (
	"gitlab.feishuwg.com/feishu/feishudrop/pkg/client"

	"github.com/spf13/cobra"
)

var (
	clientServerAddr string
	clientFile       string
	clientTaskStore  string
)

var clientCmd = &cobra.Command{
	Use:   "client",
	Short: "Start the file transfer client",
	RunE: func(cmd *cobra.Command, args []string) error {
		c := client.NewClient(clientTaskStore)
		return c.UploadFile(clientServerAddr, clientFile)
	},
}

func init() {
	clientCmd.Flags().StringVarP(&clientServerAddr, "server", "s", "http://localhost:8080", "Server address")
	clientCmd.Flags().StringVarP(&clientFile, "file", "f", "", "File to upload")
	clientCmd.Flags().StringVar(&clientTaskStore, "task-store", "./client_tasks.json", "Path to store client tasks")
	clientCmd.MarkFlagRequired("file")
}
