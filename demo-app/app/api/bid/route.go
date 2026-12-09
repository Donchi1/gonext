package main

import (
	"bufio"
	"encoding/json"
	"os"
)

func main() {
	scanner := bufio.NewScanner(os.Stdin)
	enc := json.NewEncoder(os.Stdout)
	for scanner.Scan() {
		var req map[string]any
		_ = json.Unmarshal(scanner.Bytes(), &req)
		_ = enc.Encode(map[string]any{
			"ok":     true,
			"engine": "Warm Go Worker",
			"bid":    250,
		})
	}
}
