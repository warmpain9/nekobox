package boxbox

import (
	"context"

	"github.com/miekg/dns"
	"github.com/sagernet/sing-box/adapter"
)

type asyncDNSRouter struct {
	adapter.DNSRouter
}

var asyncDNSSem = make(chan struct{}, 256)

func (r *asyncDNSRouter) ExchangeAsync(ctx context.Context, message *dns.Msg, options adapter.DNSQueryOptions, callback func(*dns.Msg, error)) {
	select {
	case asyncDNSSem <- struct{}{}:
		go func() {
			defer func() { <-asyncDNSSem }()
			r.DNSRouter.ExchangeAsync(ctx, message, options, callback)
		}()
	case <-ctx.Done():
		if callback != nil {
			callback(nil, ctx.Err())
		}
	}
}
