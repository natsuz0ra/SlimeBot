package domain

import "testing"

func TestIsAzureHost(t *testing.T) {
	for host, want := range map[string]bool{
		"demo.openai.azure.com":             true,
		"demo.cognitiveservices.azure.com":  true,
		"demo.services.ai.azure.com":        true,
		"openai.azure.com":                  false,
		".openai.azure.com":                 false,
		"demo.openai.azure.com.example.org": false,
		"demo-openai.azure.com":             false,
	} {
		if got := IsAzureHost(host); got != want {
			t.Errorf("IsAzureHost(%q) = %v, want %v", host, got, want)
		}
	}
}
