package agent

import "sync"

// waker holds the machine awake until stop runs.
// A missing OS tool returns an error. The command still runs.
type waker interface {
	start() (stop func(), err error)
}

// awake counts in-flight jobs and synchronous commands and holds one OS
// lock for the whole set.
type awake struct {
	mu   sync.Mutex
	n    int
	stop func()
	w    waker
	note func(string)
}

func (a *awake) enter() {
	if a == nil || a.w == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.n++
	if a.n != 1 {
		return
	}
	stop, err := a.w.start()
	if err != nil {
		a.say("keep-awake unavailable: " + err.Error())
		return
	}
	a.stop = stop
	a.say("keep-awake on")
}

func (a *awake) leave() {
	if a == nil || a.w == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.n == 0 {
		return
	}
	a.n--
	if a.n > 0 || a.stop == nil {
		return
	}
	a.stop()
	a.stop = nil
	a.say("keep-awake off")
}

func (a *awake) say(msg string) {
	if a.note != nil {
		a.note(msg)
	}
}
