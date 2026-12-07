//go:build !windows

package main

import "fmt"

type SendRequest struct {
	TargetName string `json:"targetName"`
	TargetKey  string `json:"targetKey"`
	TargetType string `json:"targetType"`
	Message    string `json:"message"`
	Mode       string `json:"mode"`
	FilePath   string `json:"filePath"`
	StatusText string `json:"statusText"`
}

type ReactRequest struct {
	ChatKey   string `json:"chatKey"`
	MessageID string `json:"messageId"`
	Emoji     string `json:"emoji"`
	Date      string `json:"date"`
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

func reactViaOutputMessenger(req ReactRequest) (SendResult, error) {
	return SendResult{OK: false, Detail: "Windows-only bridge"}, fmt.Errorf("reaction bridge is only supported on Windows")
}

func diagnoseOutputMessengerBridge() (BridgeDiagnostics, error) {
	return BridgeDiagnostics{Details: "Windows-only bridge"}, nil
}

func openLocalFile(cleanPath string) error {
	return fmt.Errorf("opening local files is only supported on Windows")
}

func revealLocalFile(cleanPath string) error {
	return fmt.Errorf("revealing local files is only supported on Windows")
}
