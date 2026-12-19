package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"github.com/Cosine16/Dist-Infer/node-serv/manager/internal/manager"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

func main() {
	if len(os.Args) < 2 {
		log.Fatal("manager init|serve|doctor|join|leave|status [-dir path] [-server URL]")
	}
	dir := flag.String("dir", "manager-data", "node data directory")
	server := flag.String("server", "", "scheduler URL")
	offline := flag.Bool("offline", false, "initialize without installing dependencies")
	backend := flag.String("backend", "auto", "auto, cpu or vulkan")
	flag.CommandLine.Parse(os.Args[2:])
	path, e := filepath.Abs(*dir)
	check(e)
	c, e := manager.Init(path)
	check(e)
	switch os.Args[1] {
	case "init":
		fmt.Println(path)
		if *offline {
			return
		}
	case "join", "leave":
		c.Server = ""
		if os.Args[1] == "join" {
			c.Server = strings.TrimRight(*server, "/")
			if c.Server == "" || !manager.Allowed(c) {
				log.Fatal("invalid or insecure scheduler")
			}
		}
		check(manager.Save(path, c))
		fmt.Println("saved; restart manager")
		return
	case "status", "doctor", "serve":
	default:
		log.Fatal("unknown command")
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	m, e := manager.Open(ctx, path, c)
	check(e)
	if os.Args[1] == "init" {
		e = m.Bootstrap(*backend)
		m.Close()
		check(e)
		return
	}
	if os.Args[1] != "serve" {
		defer m.Close()
		json.NewEncoder(os.Stdout).Encode(map[string]any{"id": c.Id, "server": c.Server, "dependencies": m.Dependencies(), "models": len(m.Models), "instances": len(m.Instances)})
		return
	}
	token := os.Getenv("MANAGER_TOKEN")
	if len(token) < 24 || !manager.Allowed(c) {
		log.Fatal("check MANAGER_TOKEN (minimum 24 characters), TLS and listen address")
	}
	s := http.Server{Addr: c.Listen, Handler: m.Handler(token), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, IdleTimeout: time.Minute}
	ln, e := net.Listen("tcp", c.Listen)
	check(e)
	m.Start()
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		<-ctx.Done()
		grace, end := context.WithTimeout(context.Background(), 5*time.Second)
		defer end()
		if s.Shutdown(grace) != nil {
			s.Close()
		}
	}()
	if c.Certificate != "" {
		e = s.ServeTLS(ln, c.Certificate, c.Key)
	} else {
		e = s.Serve(ln)
	}
	cancel()
	<-stopped
	m.Close()
	if e != http.ErrServerClosed {
		check(e)
	}
}
func check(e error) {
	if e != nil {
		log.Fatal(e)
	}
}
