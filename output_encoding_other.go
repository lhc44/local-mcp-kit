//go:build !windows

package main

func decodeLegacyOutput([]byte, string) (string, bool) { return "", false }
