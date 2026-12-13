package main

import (
	"net/http"
	"time"
)

const endpoint = "http://127.0.0.1:11434/v1/systemone"

type question struct {
	Type         string `json:"type"`
	Instructions string `json:"instructions"`
}
type request struct {
	Model     string              `json:"model"`
	State     string              `json:"state"`
	Questions map[string]question `json:"questions"`
}
type cell struct{ row, col int }
type batch struct {
	body []byte
	keys map[string]cell
}

func client() *http.Client {
	return &http.Client{Timeout: 60 * time.Second,
		Transport:     &http.Transport{Proxy: nil, DisableCompression: true, MaxResponseHeaderBytes: 16 << 10},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}
