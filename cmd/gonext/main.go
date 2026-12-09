package main

import (
	"fmt"
	"os"

    "gonext/packages/cli"
    "github.com/redis/go-redis/v9"
    "github.com/spf13/cobra"
)

func main() {
	rootCmd := &cobra.Command{
		Use:   "gonext",
		Short: "Zero-timeout polyglot runtime & durable workflows for Next.js",
	}

	// Command 1: `gonext init` -> Creates AI editor rules (.cursorrules / CLAUDE.md)
	initCmd := &cobra.Command{
		Use:   "init",
		Short: "Generate .cursorrules and CLAUDE.md for AI vibe-coding editors",
		RunE: func(cmd *cobra.Command, args []string) error {
			rules := `# goNext AI & Vibe-Coder Rules
- Use standard Next.js App Router for React UI pages.
- Add "use gonext"; at line 1 of any route.js/ts needing zero timeouts or high concurrency.
- Import { serveWorkflow } from "@gonext/core" and use step.run() + step.sleep() for durable jobs.
- Write plain English in app/infra.prompt to declare WebSocket rooms, Redis KV stores, or crons.
`
			_ = os.WriteFile(".cursorrules", []byte(rules), 0644)
			_ = os.WriteFile("CLAUDE.md", []byte(rules), 0644)
			fmt.Println("✅ Generated .cursorrules and CLAUDE.md!")
			return nil
		},
	}

	// Command 2: `gonext dev` -> Scans app/, compiles bundles, and starts unified server on :3000
	devCmd := &cobra.Command{
		Use:   "dev",
		Short: "Start the unified goNext local runtime and visual inspector",
		RunE: func(cmd *cobra.Command, args []string) error {
			cwd, err := os.Getwd()
			if err != nil {
				return err
			}

			manifest, err := cli.ScanAppDirectory(cwd)
			if err != nil {
				return err
			}

			redisAddr := os.Getenv("REDIS_ADDR")
			if redisAddr == "" {
				redisAddr = "localhost:6379"
			}
			rdb := redis.NewClient(&redis.Options{Addr: redisAddr})

			return cli.StartDevProxy(cwd, manifest, rdb)
		},
	}

	rootCmd.AddCommand(initCmd, devCmd)
	if err := rootCmd.Execute(); err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
}
