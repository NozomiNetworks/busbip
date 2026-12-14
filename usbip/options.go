package usbip

// Option configures the USB/IP backend.
type Option func(*options)

type options struct {
	listenAddress string
}

func defaultOptions() options {
	return options{listenAddress: ":3240"}
}

// WithListenAddress sets the TCP listen address used by ListenAndServe when
// called without an explicit address.
func WithListenAddress(addr string) Option {
	return func(o *options) {
		o.listenAddress = addr
	}
}
