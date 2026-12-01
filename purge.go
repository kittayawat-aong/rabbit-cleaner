package main

import (
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// parsePurgeRules parses "queue1:0,queue2:1000" into queue name -> threshold.
// Rules may be separated by "," or ";".
func parsePurgeRules(raw string) (map[string]int, error) {
	rules := map[string]int{}

	entries := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';'
	})

	for _, entry := range entries {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}

		// split on the last ":" because queue names may contain ":"
		i := strings.LastIndex(entry, ":")
		if i < 0 {
			return nil, fmt.Errorf("rule %q: expected queue:threshold", entry)
		}

		name := strings.TrimSpace(entry[:i])
		if name == "" {
			return nil, fmt.Errorf("rule %q: queue name is empty", entry)
		}

		threshold, err := strconv.Atoi(strings.TrimSpace(entry[i+1:]))
		if err != nil || threshold < 0 {
			return nil, fmt.Errorf("rule %q: threshold must be a number >= 0", entry)
		}

		if _, ok := rules[name]; ok {
			return nil, fmt.Errorf("queue %q has more than one rule", name)
		}

		rules[name] = threshold
	}

	if len(rules) == 0 {
		return nil, fmt.Errorf("RABBITMQ_PURGE_RULES is required")
	}

	return rules, nil
}

func cmdPurge(cfg Config, args []string) {
	fs := flag.NewFlagSet("purge", flag.ExitOnError)
	doDelete := fs.Bool("delete", false, "actually purge messages")
	fs.Parse(args)

	// validate every rule before touching the broker
	rules, err := parsePurgeRules(os.Getenv("RABBITMQ_PURGE_RULES"))
	if err != nil {
		fatal("%v", err)
	}

	queues, err := getQueues(cfg)
	if err != nil {
		fatal("%v", err)
	}

	found := map[string]bool{}
	var candidates []Queue

	for _, q := range queues {
		threshold, ok := rules[q.Name]
		if !ok {
			continue
		}

		found[q.Name] = true

		// only ready messages can be purged, unacked ones stay in the queue
		match := q.MessagesReady > threshold

		status := "skip"
		if match {
			status = "PURGE"
			candidates = append(candidates, q)
		}

		fmt.Printf(
			"%-5s  %s  ready=%d threshold=%d vhost=%s\n",
			status,
			q.Name,
			q.MessagesReady,
			threshold,
			q.Vhost,
		)
	}

	for name := range rules {
		if !found[name] {
			fmt.Printf("WARN   %s: queue not found\n", name)
		}
	}

	if !*doDelete {
		fmt.Printf("\nDRY RUN — %d queues would be purged\n", len(candidates))
		fmt.Println("Run with --delete to actually purge them.")
		return
	}

	fmt.Printf("\nPurging %d queues...\n\n", len(candidates))

	success := 0
	failed := 0

	for _, q := range candidates {
		if err := purgeQueue(cfg, q); err != nil {
			failed++
			fmt.Printf("FAIL  %s vhost=%s: %v\n", q.Name, q.Vhost, err)
			continue
		}

		success++
		fmt.Printf("OK    %s vhost=%s\n", q.Name, q.Vhost)
	}

	fmt.Printf("\nDone: %d purged, %d failed\n", success, failed)

	if failed > 0 {
		os.Exit(1)
	}
}

// purgeQueue removes the ready messages and keeps the queue itself.
func purgeQueue(cfg Config, q Queue) error {
	endpoint := fmt.Sprintf(
		"%s/api/queues/%s/%s/contents",
		cfg.APIURL,
		url.PathEscape(q.Vhost),
		url.PathEscape(q.Name),
	)

	req, err := http.NewRequest(http.MethodDelete, endpoint, nil)
	if err != nil {
		return err
	}

	req.SetBasicAuth(cfg.Username, cfg.Password)

	client := &http.Client{
		Timeout: 60 * time.Second,
	}

	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()

	if res.StatusCode != http.StatusNoContent {
		body, _ := io.ReadAll(res.Body)
		return fmt.Errorf("HTTP %s: %s", res.Status, string(body))
	}

	return nil
}
