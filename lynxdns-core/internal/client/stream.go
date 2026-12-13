package client

import (
	"context"
	"errors"
	"io"
	"net"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/miekg/dns"
)

// Each upstream owns its TCP or TLS connections. A connection is checked
// out exclusively for one question, so concurrent clients can reuse DNS IDs.
type streamPool struct {
	mu      sync.Mutex
	idle    []*idleStream
	retired bool
}

type idleStream struct {
	conn  *dns.Conn
	timer *time.Timer
}

// Busy connections do not hold up another query. Limit the number of sockets
// retained after a burst, especially on routers with small descriptor budgets.
const maxIdleStreams = 4

func (p *streamPool) take() *dns.Conn {
	p.mu.Lock()
	defer p.mu.Unlock()
	for len(p.idle) != 0 {
		last := len(p.idle) - 1
		entry := p.idle[last]
		p.idle[last] = nil
		p.idle = p.idle[:last]
		// Once the timer has fired, its callback owns the close.
		if entry.timer.Stop() {
			return entry.conn
		}
	}
	return nil
}

func (p *streamPool) put(conn *dns.Conn, timeout time.Duration) {
	p.mu.Lock()
	if p.retired || len(p.idle) >= maxIdleStreams || timeout <= 0 {
		p.mu.Unlock()
		_ = conn.Close()
		return
	}
	entry := &idleStream{conn: conn}
	p.idle = append(p.idle, entry)
	entry.timer = time.AfterFunc(timeout, func() {
		p.mu.Lock()
		if idx := slices.Index(p.idle, entry); idx >= 0 {
			p.idle = slices.Delete(p.idle, idx, idx+1)
		}
		p.mu.Unlock()
		_ = conn.Close()
	})
	p.mu.Unlock()
}

// In-flight queries finish on their original peer. Their connections
// will be closed when returned.
func (p *streamPool) retire() {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.retired = true
	idle := p.idle
	p.idle = nil
	p.mu.Unlock()
	for _, entry := range idle {
		if entry.timer.Stop() {
			_ = entry.conn.Close()
		}
	}
}

func reusableQuery(m *dns.Msg) bool {
	if m.Response || m.Opcode != dns.OpcodeQuery || len(m.Question) != 1 ||
		len(m.Answer) != 0 || len(m.Ns) != 0 {
		return false
	}
	q := m.Question[0]
	if q.Qclass != dns.ClassINET || q.Qtype == dns.TypeAXFR || q.Qtype == dns.TypeIXFR {
		return false
	}
	// Keep signed messages and client-specific EDNS options on their own
	// connection. Only ordinary queries are eligible for a reconnect.
	if len(m.Extra) == 0 {
		return true
	}
	opt, ok := m.Extra[0].(*dns.OPT)
	return len(m.Extra) == 1 && ok && opt.Version() == 0 && len(opt.Option) == 0
}

func (p *streamPool) exchange(ctx context.Context, c *dns.Client, query *dns.Msg, address string) (*dns.Msg, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if idle := p.take(); idle != nil {
		answer, err := p.ask(ctx, c, query, idle)
		if err == nil || ctx.Err() != nil || !streamClosed(err) {
			return answer, err
		}
		// The peer may close an idle stream earlier than our timer.
		// Retry once on a new connection to the same server (RFC 7766).
	}
	conn, err := c.DialContext(ctx, address)
	if err != nil {
		return nil, err
	}
	return p.ask(ctx, c, query, conn)
}

func streamClosed(err error) bool {
	var op *net.OpError
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, net.ErrClosed) ||
		(errors.As(err, &op) && !op.Timeout())
}

func (p *streamPool) ask(ctx context.Context, c *dns.Client, query *dns.Msg, conn *dns.Conn) (*dns.Msg, error) {
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	reply, _, err := c.ExchangeWithConnContext(ctx, query, conn)
	// Stop the previous owner's cancellation hook before handing a
	// successful stream to a new request.
	if !stop() {
		return nil, ctx.Err()
	}
	if err != nil {
		_ = conn.Close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	if !reply.Response || reply.Opcode != query.Opcode || len(reply.Question) != 1 ||
		reply.Question[0].Qclass != query.Question[0].Qclass || reply.Question[0].Qtype != query.Question[0].Qtype ||
		!strings.EqualFold(reply.Question[0].Name, query.Question[0].Name) {
		_ = conn.Close()
		return nil, errors.New("upstream reply does not match DNS question")
	}
	p.put(conn, c.ReadTimeout)
	return reply, nil
}
