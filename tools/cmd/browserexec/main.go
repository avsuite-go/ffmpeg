// This file is part of ffmpeg-go.
//
// ffmpeg-go is free software; you can redistribute it and/or
// modify it under the terms of the GNU Lesser General Public
// License as published by the Free Software Foundation; either
// version 2.1 of the License, or (at your option) any later version.
//
// ffmpeg-go is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the GNU
// Lesser General Public License for more details.

// Command browserexec runs a WebAssembly program in a browser without a window. Use it to test packages that need a browser:
//
//	go build -o /tmp/browserexec ./tools/cmd/browserexec
//	GOOS=js GOARCH=wasm go test -exec /tmp/browserexec ./gpu/browser/...
//
// The program runs in a worker. It can read all files of the repository, which are in its directory /repository. The files that it
// writes stay in the memory of the browser.
//
// These environment variables change the browser:
//
//	BROWSER        the path of Chrome or Chromium
//	BROWSER_FLAGS  the flags for the GPU, which replace the flags for a GPU in software
//
// The program gets the environment variables whose names start with "BROWSER" or "GO".
package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// softwareGPU has the flags for a GPU in software. A computer for tests usually has no GPU.
const softwareGPU = "--enable-unsafe-webgpu --use-webgpu-adapter=swiftshader --enable-features=Vulkan"

// browserNames lists the usual names of the browser.
var browserNames = []string{"google-chrome", "chromium", "chromium-browser", "chrome", "msedge"}

//go:embed worker.js
var worker []byte

// page starts the worker and shows its errors.
const page = `<!DOCTYPE html><title>browserexec</title><script>
const worker = new Worker("/worker.js");
worker.onerror = (e) => {
	fetch("/output", {method: "POST", body: "browserexec: " + e.message + "\n"}).then(() => fetch("/exit?code=2", {method: "POST"}));
};
</script>`

func main() {
	code, err := run(os.Args[1:], os.Stdout)
	if err != nil {
		fmt.Fprintln(os.Stderr, "browserexec:", err)
		os.Exit(2)
	}
	os.Exit(code)
}

// run starts the browser and waits for the end of the program. The result is the exit code of the program.
//
// Parameters:
//   - args: the path of the program and its arguments.
//   - output: gets the text of the program.
func run(args []string, output io.Writer) (int, error) {
	if len(args) == 0 {
		return 0, errors.New("usage: browserexec PROGRAM [ARGUMENTS]")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGQUIT)
	defer stop()
	browser, err := findBrowser()
	if err != nil {
		return 0, err
	}
	s, err := newServer(args, output)
	if err != nil {
		return 0, err
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	server := &http.Server{Handler: s.routes(), ReadHeaderTimeout: time.Minute}
	go server.Serve(listener)
	defer server.Close()

	profile, err := os.MkdirTemp("", "browserexec")
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(profile)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	// A page has access to the GPU and to the codecs only if its address is safe, such as localhost.
	command := exec.CommandContext(ctx, browser, append(flags(profile), "http://"+strings.Replace(listener.Addr().String(), "127.0.0.1", "localhost", 1))...)
	command.Cancel = func() error {
		if err := command.Process.Signal(syscall.SIGTERM); err != nil {
			return command.Process.Kill() // Windows does not have the signal.
		}
		return nil
	}
	command.WaitDelay = 5 * time.Second
	if err := command.Start(); err != nil {
		return 0, err
	}
	closed := make(chan error, 1)
	go func() { closed <- command.Wait() }()
	select {
	case code := <-s.exit:
		cancel()
		<-closed
		return code, nil
	case err := <-closed:
		return 0, fmt.Errorf("the browser stopped before the program: %w", errors.Join(err, ctx.Err()))
	}
}

// findBrowser returns the path of the browser.
func findBrowser() (string, error) {
	if path := os.Getenv("BROWSER"); path != "" {
		return path, nil
	}
	for _, name := range browserNames {
		if path, err := exec.LookPath(name); err == nil {
			return path, nil
		}
	}
	for _, variable := range []string{"ProgramFiles", "ProgramFiles(x86)", "LocalAppData"} { // These are the places on Windows.
		for _, name := range []string{`Google\Chrome\Application\chrome.exe`, `Microsoft\Edge\Application\msedge.exe`} {
			path := filepath.Join(os.Getenv(variable), name)
			if _, err := os.Stat(path); err == nil {
				return path, nil
			}
		}
	}
	return "", errors.New("there is no Chrome or Chromium; set BROWSER to its path")
}

// flags returns the arguments for the browser.
//
// Parameters:
//   - profile: an empty directory for the files of the browser.
func flags(profile string) []string {
	list := []string{"--headless=new", "--no-first-run", "--no-default-browser-check", "--disable-extensions", "--user-data-dir=" + profile}
	if os.Geteuid() == 0 {
		list = append(list, "--no-sandbox") // The sandbox does not operate for this user.
	}
	gpu, given := os.LookupEnv("BROWSER_FLAGS")
	if !given {
		gpu = softwareGPU
	}
	return append(list, strings.Fields(gpu)...)
}

// server gives the program and the files to the browser, and gets the output.
type server struct {
	program string
	root    string // The program can read the files in this directory.
	setup   setup
	output  io.Writer
	exit    chan int
}

// repository is the directory of the repository for the program.
const repository = "/repository"

// setup has the values that the worker needs to start the program.
type setup struct {
	Args      []string          `json:"args"`
	Env       map[string]string `json:"env"`
	Directory string            `json:"directory"`
}

// newServer prepares the server.
//
// Parameters: refer to run.
func newServer(args []string, output io.Writer) (*server, error) {
	directory, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	program, err := filepath.Abs(args[0])
	if err != nil {
		return nil, err
	}
	s := &server{program: program, root: directory, output: output, exit: make(chan int, 1)}
	for parent := directory; ; parent = filepath.Dir(parent) {
		if _, err := os.Stat(filepath.Join(parent, "go.work")); err == nil {
			s.root = parent
			break
		}
		if parent == filepath.Dir(parent) {
			break
		}
	}
	relative, err := filepath.Rel(s.root, directory)
	if err != nil {
		return nil, err
	}
	s.setup = setup{Args: args, Directory: path.Join(repository, filepath.ToSlash(relative)), Env: map[string]string{"TMPDIR": "/tmp", "HOME": "/tmp"}}
	for _, variable := range os.Environ() {
		// The arguments and the environment of a WebAssembly program have a maximum of 8192 bytes.
		if name, value, _ := strings.Cut(variable, "="); strings.HasPrefix(name, "BROWSER") || strings.HasPrefix(name, "GO") {
			s.setup.Env[name] = value
		}
	}
	return s, nil
}

// routes returns the addresses of the server.
func (s *server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		io.WriteString(w, page)
	})
	mux.HandleFunc("GET /worker.js", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		w.Write(worker)
	})
	mux.HandleFunc("GET /wasm_exec.js", func(w http.ResponseWriter, r *http.Request) {
		// A computer without Go can have the file next to the program.
		file := filepath.Join(filepath.Dir(s.program), "wasm_exec.js")
		if _, err := os.Stat(file); err != nil {
			root, err := exec.CommandContext(r.Context(), "go", "env", "GOROOT").Output()
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			file = filepath.Join(strings.TrimSpace(string(root)), "lib", "wasm", "wasm_exec.js")
		}
		http.ServeFile(w, r, file)
	})
	mux.HandleFunc("GET /program.wasm", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/wasm")
		http.ServeFile(w, r, s.program)
	})
	mux.HandleFunc("GET /setup.json", func(w http.ResponseWriter, _ *http.Request) { json.NewEncoder(w).Encode(s.setup) })
	mux.HandleFunc("GET /file", s.file)
	mux.HandleFunc("POST /output", func(_ http.ResponseWriter, r *http.Request) { io.Copy(s.output, r.Body) })
	mux.HandleFunc("POST /exit", func(_ http.ResponseWriter, r *http.Request) {
		code, err := strconv.Atoi(r.FormValue("code"))
		if err != nil {
			code = 2
		}
		select {
		case s.exit <- code:
		default: // The program already stopped.
		}
	})
	return mux
}

// file sends a file or the names of the files in a directory. The names have the type application/json.
//
// Parameters:
//   - w: the answer.
//   - r: the request. Its value "path" is the absolute path for the program.
func (s *server) file(w http.ResponseWriter, r *http.Request) {
	name, found := strings.CutPrefix(r.FormValue("path"), repository)
	name = strings.TrimPrefix(name, "/")
	if name == "" {
		name = "."
	}
	if !found || !filepath.IsLocal(filepath.FromSlash(name)) {
		http.NotFound(w, r)
		return
	}
	file := filepath.Join(s.root, filepath.FromSlash(name))
	entries, err := os.ReadDir(file)
	if err != nil {
		data, err := os.ReadFile(file)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Write(data)
		return
	}
	names := []string{}
	for _, e := range entries {
		names = append(names, e.Name())
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(names)
}
