package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/joho/godotenv"
	amqp "github.com/rabbitmq/amqp091-go"
)

const version = "0.1.0"

type Queue struct {
	Name       string `json:"name"`
	Vhost      string `json:"vhost"`
	Durable    bool   `json:"durable"`
	AutoDelete bool   `json:"auto_delete"`
	Exclusive  bool   `json:"exclusive"`
	Consumers  int    `json:"consumers"`
	Messages   int    `json:"messages"`

	MessagesReady int `json:"messages_ready"`
}

type Config struct {
	AMQPURL  string
	APIURL   string
	Username string
	Password string
}

func main() {
	_ = godotenv.Overload()

	if len(os.Args) < 2 {
		usage()
		os.Exit(1)
	}

	cfg := Config{
		AMQPURL:  os.Getenv("RABBITMQ_URL"),
		APIURL:   strings.TrimRight(os.Getenv("RABBITMQ_API"), "/"),
		Username: os.Getenv("RABBITMQ_USER"),
		Password: os.Getenv("RABBITMQ_PASS"),
	}

	switch os.Args[1] {
	case "create":
		cmdCreate(cfg, os.Args[2:])

	case "list":
		cmdList(cfg)

	case "count":
		cmdCount(cfg)

	case "cleanup":
		cmdCleanup(cfg, os.Args[2:])

	case "purge":
		cmdPurge(cfg, os.Args[2:])

	case "version":
		fmt.Println(version)

	default:
		usage()
		os.Exit(1)
	}
}

func usage() {
	fmt.Println(`RabbitMQ test/cleanup tool

Commands:
  create  --count 100
  list
  count
  cleanup
  cleanup --delete
  purge
  purge --delete
  version

Environment:
  RABBITMQ_URL
  RABBITMQ_API
  RABBITMQ_USER
  RABBITMQ_PASS
  RABBITMQ_PURGE_RULES  (purge only, e.g. queue1:0,queue2:1000)`)
}

// ---------------------------------------------------------
// CREATE
// ---------------------------------------------------------

func cmdCreate(cfg Config, args []string) {
	fs := flag.NewFlagSet("create", flag.ExitOnError)
	count := fs.Int("count", 100, "number of queues")
	fs.Parse(args)

	if cfg.AMQPURL == "" {
		fatal("RABBITMQ_URL is required")
	}

	conn, err := amqp.Dial(cfg.AMQPURL)
	if err != nil {
		fatal("AMQP connect: %v", err)
	}
	defer conn.Close()

	ch, err := conn.Channel()
	if err != nil {
		fatal("create channel: %v", err)
	}
	defer ch.Close()

	fmt.Printf("Creating %d durable anonymous queues...\n\n", *count)

	for i := 1; i <= *count; i++ {
		q, err := ch.QueueDeclare(
			"",    // ให้ RabbitMQ generate amq.gen-*
			true,  // durable
			false, // autoDelete
			false, // exclusive
			false, // noWait
			amqp.Table{
				"x-max-length": int32(5),
				"x-overflow":   "drop-head",
			},
		)
		if err != nil {
			fatal("declare queue #%d: %v", i, err)
		}

		fmt.Printf("%3d  %s\n", i, q.Name)
	}

	fmt.Printf("\nCreated %d queues\n", *count)
}

// ---------------------------------------------------------
// MANAGEMENT API
// ---------------------------------------------------------

const queuePageSize = 500

type queuePage struct {
	Items     []Queue `json:"items"`
	Page      int     `json:"page"`
	PageCount int     `json:"page_count"`
}

// getQueues fetches all queues page by page so a large broker
// (tens of thousands of queues) doesn't time out on a single request.
func getQueues(cfg Config) ([]Queue, error) {
	return getQueuesUntil(cfg, nil)
}

// getQueuesUntil fetches pages until the last page, or until stop(all)
// returns true (checked after each page). A nil stop fetches everything.
func getQueuesUntil(cfg Config, stop func(all []Queue) bool) ([]Queue, error) {
	if cfg.APIURL == "" {
		return nil, fmt.Errorf("RABBITMQ_API is required")
	}

	client := &http.Client{
		Timeout: 60 * time.Second,
	}

	var all []Queue

	for page := 1; ; page++ {
		p, err := getQueuePage(cfg, client, page)
		if err != nil {
			return nil, fmt.Errorf("page %d: %w", page, err)
		}

		all = append(all, p.Items...)

		fmt.Fprintf(
			os.Stderr,
			"\rFetched page %d/%d (%d queues)",
			page,
			p.PageCount,
			len(all),
		)

		if page >= p.PageCount || (stop != nil && stop(all)) {
			break
		}
	}

	fmt.Fprintln(os.Stderr)

	return all, nil
}

func getQueuePage(cfg Config, client *http.Client, page int) (*queuePage, error) {
	q := url.Values{}
	q.Set("page", fmt.Sprint(page))
	q.Set("page_size", fmt.Sprint(queuePageSize))
	// only the fields we use, keeps responses small
	q.Set("columns", "name,vhost,durable,auto_delete,exclusive,consumers,messages,messages_ready")

	req, err := http.NewRequest(
		http.MethodGet,
		cfg.APIURL+"/api/queues?"+q.Encode(),
		nil,
	)
	if err != nil {
		return nil, err
	}

	req.SetBasicAuth(cfg.Username, cfg.Password)

	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()

	if res.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(res.Body)
		return nil, fmt.Errorf(
			"RabbitMQ API returned %s: %s",
			res.Status,
			string(body),
		)
	}

	var p queuePage

	if err := json.NewDecoder(res.Body).Decode(&p); err != nil {
		return nil, err
	}

	return &p, nil
}

func isGeneratedQueue(q Queue) bool {
	return strings.HasPrefix(q.Name, "amq.gen-")
}

func isCleanupCandidate(q Queue) bool {
	return isGeneratedQueue(q) &&
		q.Consumers == 0 &&
		q.Messages == 0
}

// ---------------------------------------------------------
// LIST
// ---------------------------------------------------------

func cmdList(cfg Config) {
	queues, err := getQueues(cfg)
	if err != nil {
		fatal("%v", err)
	}

	fmt.Printf(
		"%-45s %-10s %-10s %-10s\n",
		"QUEUE",
		"MESSAGES",
		"CONSUMERS",
		"VHOST",
	)

	fmt.Println(strings.Repeat("-", 80))

	for _, q := range queues {
		if !isGeneratedQueue(q) {
			continue
		}

		fmt.Printf(
			"%-45s %-10d %-10d %-10s\n",
			q.Name,
			q.Messages,
			q.Consumers,
			q.Vhost,
		)
	}
}

// ---------------------------------------------------------
// COUNT
// ---------------------------------------------------------

func cmdCount(cfg Config) {
	queues, err := getQueues(cfg)
	if err != nil {
		fatal("%v", err)
	}

	var generated int
	var candidates int

	for _, q := range queues {
		if isGeneratedQueue(q) {
			generated++
		}

		if isCleanupCandidate(q) {
			candidates++
		}
	}

	fmt.Printf("Total queues:             %d\n", len(queues))
	fmt.Printf("amq.gen-* queues:         %d\n", generated)
	fmt.Printf("Cleanup candidates:       %d\n", candidates)
}

// ---------------------------------------------------------
// CLEANUP
// ---------------------------------------------------------

func cmdCleanup(cfg Config, args []string) {
	fs := flag.NewFlagSet("cleanup", flag.ExitOnError)
	doDelete := fs.Bool("delete", false, "actually delete queues")
	limit := fs.Int("limit", 0, "max queues to list/delete per run (0 = no limit)")
	fs.Parse(args)

	countCandidates := func(qs []Queue) int {
		n := 0
		for _, q := range qs {
			if isCleanupCandidate(q) {
				n++
			}
		}
		return n
	}

	// With --limit, stop fetching as soon as enough candidates are found.
	var stop func([]Queue) bool
	if *limit > 0 {
		stop = func(all []Queue) bool {
			return countCandidates(all) >= *limit
		}
	}

	queues, err := getQueuesUntil(cfg, stop)
	if err != nil {
		fatal("%v", err)
	}

	var candidates []Queue

	for _, q := range queues {
		if isCleanupCandidate(q) {
			candidates = append(candidates, q)
		}
	}

	if *limit > 0 && len(candidates) > *limit {
		candidates = candidates[:*limit]
	}

	if *limit > 0 {
		fmt.Printf("Selected %d cleanup candidates (limit %d)\n\n", len(candidates), *limit)
	} else {
		fmt.Printf("Found %d cleanup candidates\n\n", len(candidates))
	}

	for _, q := range candidates {
		fmt.Printf(
			"%s  messages=%d consumers=%d vhost=%s\n",
			q.Name,
			q.Messages,
			q.Consumers,
			q.Vhost,
		)
	}

	if !*doDelete {
		fmt.Println("\nDRY RUN — nothing was deleted")
		fmt.Println("Run with --delete to actually delete them.")
		return
	}

	fmt.Printf("\nDeleting %d queues...\n\n", len(candidates))

	success := 0
	failed := 0

	for _, q := range candidates {
		err := deleteQueue(cfg, q)

		if err != nil {
			failed++
			fmt.Printf("FAIL  %s: %v\n", q.Name, err)
			continue
		}

		success++
		fmt.Printf("OK    %s\n", q.Name)
	}

	fmt.Printf(
		"\nDone: %d deleted, %d failed\n",
		success,
		failed,
	)
}

func deleteQueue(cfg Config, q Queue) error {
	endpoint := fmt.Sprintf(
		"%s/api/queues/%s/%s",
		cfg.APIURL,
		url.PathEscape(q.Vhost),
		url.PathEscape(q.Name),
	)

	req, err := http.NewRequest(
		http.MethodDelete,
		endpoint,
		bytes.NewReader(nil),
	)
	if err != nil {
		return err
	}

	req.SetBasicAuth(cfg.Username, cfg.Password)

	client := &http.Client{
		Timeout: 10 * time.Second,
	}

	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()

	if res.StatusCode != http.StatusNoContent {
		body, _ := io.ReadAll(res.Body)

		return fmt.Errorf(
			"HTTP %s: %s",
			res.Status,
			string(body),
		)
	}

	return nil
}

func fatal(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "ERROR: "+format+"\n", args...)
	os.Exit(1)
}
