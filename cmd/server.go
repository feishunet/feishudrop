package cmd

import (
	"feishudrop/internal/server"

	"github.com/spf13/cobra"
)

var (
	serverPort int
	serverHost string
)

var serverCmd = &cobra.Command{
	Use:   "server",
	Short: "Start the file transfer server",
	RunE: func(cmd *cobra.Command, args []string) error {
		return server.Start(serverHost, serverPort)
	},
}

func init() {
	serverCmd.Flags().IntVarP(&serverPort, "port", "p", 8080, "Server port")
	serverCmd.Flags().StringVarP(&serverHost, "host", "H", "0.0.0.0", "Server host")
}
