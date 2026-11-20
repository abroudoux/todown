package core

import "os"

// awaker keeps the computer from going to sleep on its own while on.
type awaker interface{ set(on bool) }

// inhibitSleep starts preventing idle sleep (the display may still turn
// off) and returns how to stop. It returns (nil, nil) where unsupported.
var inhibitSleep = osInhibitSleep

// keepAwake prevents idle sleep while films download or convert, and
// releases it when there is nothing to do or the host stops.
type keepAwake struct {
	logf func(format string, args ...any)
	stop func()
}

func (k *keepAwake) set(on bool) {
	switch {
	case on && k.stop == nil:
		stop, err := inhibitSleep()
		if err != nil {
			k.logf("impossible d'empêcher la mise en veille: %v", err)
			return
		}
		if stop == nil {
			return
		}
		k.stop = stop
		k.logf("mise en veille empêchée pendant les téléchargements")
	case !on && k.stop != nil:
		k.stop()
		k.stop = nil
		k.logf("mise en veille de nouveau autorisée")
	}
}

// notify shows a desktop notification (best effort). TODOWN_NO_NOTIFY
// turns them off.
func notify(title, msg string) {
	if os.Getenv("TODOWN_NO_NOTIFY") != "" {
		return
	}
	osNotify(title, msg)
}
