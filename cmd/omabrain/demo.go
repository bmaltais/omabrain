package main

import (
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/bmaltais/omabrain/internal/act"
	"github.com/bmaltais/omabrain/internal/blend"
	"github.com/bmaltais/omabrain/internal/demo"
	"github.com/bmaltais/omabrain/internal/layer"
	"github.com/bmaltais/omabrain/internal/term"
)

// demoThink is how long a brain of the demo takes to answer at speed 1.
// thinkMin keeps one round's lines ahead of the next one's at speed 0.
const (
	demoThink = 1500 * time.Millisecond
	thinkMin  = 20 * time.Millisecond
)

// onSignal runs clean when the window is closed or omabrain is killed, which
// can end the process without its deferred calls, then lets the signal end it.
// The wait lets a shell line that runs be ended first (term/hangup.go). stop
// takes the handler away.
func onSignal(clean func()) (stop func()) {
	signals, stopped := make(chan os.Signal, 1), make(chan struct{})
	for _, s := range []os.Signal{syscall.SIGHUP, syscall.SIGTERM} {
		if !signal.Ignored(s) { // under nohup it stays so
			signal.Notify(signals, s)
		}
	}
	go func() {
		select {
		case <-stopped:
		case s := <-signals:
			clean()
			time.Sleep(time.Second)
			signal.Reset(s)
			syscall.Kill(os.Getpid(), s.(syscall.Signal))
		}
	}()
	return func() {
		signal.Stop(signals)
		close(stopped)
	}
}

// runDemo starts the terminal in the scratch world of --demo
// (docs/terminal-look.md, "Demo mode").
func runDemo(stderr io.Writer, speed float64, d deps) int {
	think := thinkMin
	if speed > 0 {
		think = max(thinkMin, time.Duration(float64(demoThink)/speed))
	}
	world, err := demo.New(think)
	if err != nil {
		fmt.Fprintln(stderr, "omabrain:", err)
		return 1
	}
	defer world.Close()
	defer onSignal(func() { world.Close() })()
	defer world.Isolate()()
	fmt.Fprintf(stderr, "omabrain: demo: the brains are scripted and no model is called. The scratch home %s is removed on exit. A key stops the script; what you type then runs for real.\n", world.Home)
	cfg := term.Config{Brains: blend.Start(world.Options(os.Getenv)), Prompt: layer.NewComposer(layer.Env{Home: world.Home}, act.System),
		Dir: world.Dir, Home: world.Home, History: term.LoadHistory(term.HistoryPath(os.Getenv, world.Home)),
		Replay: world.Replay, ReplaySpeed: speed}
	if err := d.terminal(cfg); err != nil {
		fmt.Fprintln(stderr, "omabrain:", err)
		return 1
	}
	return 0
}
