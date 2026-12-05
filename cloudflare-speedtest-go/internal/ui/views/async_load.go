package views

// asyncLoad is owned by the UI goroutine. At most one worker runs per loader;
// while it runs, only the latest requested load is retained. A generation also
// rejects A -> B -> A responses, even though the final key matches the first.
type asyncLoad[K comparable] struct {
	running bool
	key     K
	seq     uint64
	pending func()
}

func (l *asyncLoad[K]) request(key K, post func(func()), valid func() bool, work func() func()) {
	if l.running && l.key == key {
		return
	}
	l.key = key
	l.seq++
	seq := l.seq
	start := func() {
		l.running = true
		go func() {
			apply := work()
			post(func() {
				if l.seq == seq && valid() {
					apply()
				}
				l.running = false
				if next := l.pending; next != nil {
					l.pending = nil
					next()
				}
			})
		}()
	}
	if l.running {
		l.pending = start
	} else {
		start()
	}
}

type dataScope struct {
	version uint64
	ipType  string
	useTLS  bool
}

func currentScope(host Host) dataScope {
	cfg := host.Service().GetConfig()
	return dataScope{host.Service().DataVersion(), cfg.Test.IPType, cfg.Test.UseTLS}
}
