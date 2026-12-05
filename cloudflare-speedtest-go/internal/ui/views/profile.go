package views

// profileSwitch keeps config writes off the frame goroutine and prevents
// another profile action from being built from stale config while saving.
type profileSwitch struct {
	pending bool
}

func (p *profileSwitch) apply(host Host, ipType, method string, useTLS bool, success func()) {
	if p.pending {
		return
	}
	p.pending = true
	svc := host.Service()
	host.RunAsync(func() error {
		return svc.SetTestProfile(ipType, method, useTLS)
	}, func(err error) {
		p.pending = false
		if err != nil {
			host.ShowToast(err.Error(), true)
			return
		}
		host.SyncConfigViews()
		if success != nil {
			success()
		}
	})
	host.Invalidate()
}
