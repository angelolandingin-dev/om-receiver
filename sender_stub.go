//go:build !windows

package main

import "fmt"

type SendRequest struct {
	TargetName string `json:"targetName"`
	TargetType string `json:"targetType"`
	Message    string `json:"message"`
	Mode       string `json:"mode"`
	FilePath   string `json:"filePath"`
	StatusText string `json:"statusText"`
}

type SendResult struct {
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
	Window string `json:"window"`
	Method string `json:"method"`
}

type BridgeDiagnostics struct {
	ProcessFound bool     `json:"processFound"`
	PID          int      `json:"pid"`
	Windows      []string `json:"windows"`
	Details      string   `json:"details"`
}

func sendViaOutputMessenger(req SendRequest) (SendResult, error) {
	return SendResult{OK: false, Detail: "Windows-only bridge"}, fmt.Errorf("sending bridge is only supported on Windows")
}

func diagnoseOutputMessengerBridge() (BridgeDiagnostics, error) {
	return BridgeDiagnostics{Details: "Windows-only bridge"}, nil
}
