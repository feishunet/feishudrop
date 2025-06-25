package client

import (
	"encoding/json"
	"gitlab.feishuwg.com/feishu/feishudrop/pkg/types"
	"os"
)

// SaveTasks saves all tasks to a local JSON file
func SaveTasks(tasks []*types.TransferTask, storePath string) error {
	storeMu.Lock()
	defer storeMu.Unlock()
	f, err := os.Create(storePath)
	if err != nil {
		return err
	}
	defer f.Close()
	return json.NewEncoder(f).Encode(tasks)
}

// LoadTasks loads all tasks from a local JSON file
func LoadTasks(storePath string) ([]*types.TransferTask, error) {
	storeMu.Lock()
	defer storeMu.Unlock()
	f, err := os.Open(storePath)
	if err != nil {
		if os.IsNotExist(err) {
			return []*types.TransferTask{}, nil
		}
		return nil, err
	}
	defer f.Close()
	var tasks []*types.TransferTask
	err = json.NewDecoder(f).Decode(&tasks)
	return tasks, err
}
