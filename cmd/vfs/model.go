package main

import (
	"fmt"

	"github.com/TrNgTien/vfs/internal/embed"
	"github.com/TrNgTien/vfs/internal/index"
	"github.com/spf13/cobra"
)

var modelCmd = &cobra.Command{
	Use:   "model",
	Short: "Manage the optional embedding model",
}

var modelPullCmd = &cobra.Command{
	Use:   "pull",
	Short: "Download the embedding model (about 33 MB) used to rank suggestions",
	Long:  "Download a small code embedding model from Hugging Face into ~/.vfs/models. It runs locally: no code leaves this machine. Without it, suggestions use full-text ranking only.",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		data, err := index.Dir()
		if err != nil {
			return err
		}
		fmt.Printf("Downloading %s ...\n", embed.ID)
		dir, err := embed.Pull(data)
		if err != nil {
			return err
		}
		fmt.Printf("Saved to %s\n", dir)
		return nil
	},
}

func init() {
	modelCmd.AddCommand(modelPullCmd)
}
