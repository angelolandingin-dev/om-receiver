//go:build !windows

package main

import "fmt"

type BridgeStatus struct {
	Running     bool     `json:"running"`
	ProcessID   int      `json:"processId"`
	OpenWindows []string `json:"openWindows"`
	Error       string   `json:"error"`
}

func queryBridgeStatus() BridgeStatus {
	return BridgeStatus{
		Running:     false,
		OpenWindows: []string{},
		Error:       "Output Messenger bridge is only supported on Windows",
	}
}

func bridgeSendViaUIA(targetName, text string, isRoom bool) error {
	return fmt.Errorf("sending via Output Messenger bridge requires Windows")
}

func bridgeSendFileViaUIA(targetName, filePath string, isRoom bool) error {
	return fmt.Errorf("file sending via Output Messenger bridge requires Windows")
}

func bridgeOpenOfficialWindow(targetName string) error {
	return fmt.Errorf("opening Output Messenger window requires Windows")
}
