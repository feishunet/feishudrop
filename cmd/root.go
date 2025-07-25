package cmd

import (
	"github.com/spf13/cobra"
)

var rootCmd = &cobra.Command{
	Use:   "feishudrop",
	Short: "A P2P file transfer tool based on HTTP protocol",
	Long: `Feishudrop is a P2P file transfer tool that supports:
- Resume broken transfers
- Real-time transfer rate statistics
- Upload task management
- Pause/Resume/Cancel/Retry uploads
- Upload history`,
}

func Execute() error {
	return rootCmd.Execute()
}

func init() {
	rootCmd.AddCommand(serverCmd)
	rootCmd.AddCommand(clientCmd)
	rootCmd.AddCommand(taskCmd)
}
