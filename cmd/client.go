package cmd

import (
	"feishudrop/internal/client"

	"github.com/spf13/cobra"
)

var (
	clientServerAddr string
	clientFile       string
)

var clientCmd = &cobra.Command{
	Use:   "client",
	Short: "Start the file transfer client",
	RunE: func(cmd *cobra.Command, args []string) error {
		return client.Start(clientServerAddr, clientFile)
	},
}

func init() {
	clientCmd.Flags().StringVarP(&clientServerAddr, "server", "s", "http://localhost:8080", "Server address")
	clientCmd.Flags().StringVarP(&clientFile, "file", "f", "", "File to upload")
	clientCmd.MarkFlagRequired("file")
}
