package main

import (
	"gitlab.feishuwg.com/feishu/feishudrop/cmd"
	"log"
)

func main() {
	if err := cmd.Execute(); err != nil {
		log.Fatal(err)
	}
}
