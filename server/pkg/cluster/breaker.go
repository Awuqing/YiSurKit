package cluster

import "time"

type Stats struct {
	Closed          bool            `json:"closed"`
	Discovery       string          `json:"discovery"`
	InFlight        int             `json:"inFlight"`
	Requests        uint64          `json:"requests"`
	Rejected        uint64          `json:"rejected"`
	Failures        uint64          `json:"failures"`
	Attempts        uint64          `json:"attempts"`
	Retries         uint64          `json:"retries"`
	DiscoveryErrors uint64          `json:"discoveryErrors"`
	Instances       []InstanceStats `json:"instances"`
}

type InstanceStats struct {
	Address             string `json:"address"`
	State               string `json:"state"` // ready、open 或 half_open
	InFlight            int    `json:"inFlight"`
	Attempts            uint64 `json:"attempts"`
	Failures            uint64 `json:"failures"`
	ConsecutiveFailures int    `json:"consecutiveFailures"`
}

type instance struct {
	endpoint
	stats      InstanceStats
	nextProbe  time.Time
	probing    bool
	generation uint64
}

type attempt struct {
	node       *instance
	generation uint64
}

// Stats 是本进程的只读快照，不主动探测后端。地址和内部服务状态应仅供授权的监控端使用。
func (c *Client) Stats() Stats {
	c.mu.Lock()
	defer c.mu.Unlock()
	result := c.stats
	result.Closed = c.closed
	result.Instances = make([]InstanceStats, 0, len(c.instances))
	now := time.Now()
	switch {
	case c.closed:
		result.Discovery = "closed"
	case c.resolving != nil:
		result.Discovery = "refreshing"
	case c.discoveryErr != nil:
		result.Discovery = "failed"
	case len(c.instances) == 0:
		result.Discovery = "pending"
	case !c.fixed && !now.Before(c.nextRefresh):
		result.Discovery = "expired"
	default:
		result.Discovery = "ready"
	}
	for _, node := range c.instances {
		v := node.stats
		v.Address = node.address()
		switch {
		case now.Before(node.nextProbe):
			v.State = "open"
		case !node.nextProbe.IsZero():
			v.State = "half_open"
		default:
			v.State = "ready"
		}
		result.Instances = append(result.Instances, v)
	}
	return result
}

func (c *Client) begin() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return ErrClosed
	}
	if c.stats.InFlight >= c.options.MaxInFlight {
		c.stats.Rejected++
		return ErrBusy
	}
	c.stats.InFlight++
	c.stats.Requests++
	return nil
}

func (c *Client) end(failed bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stats.InFlight--
	if failed {
		c.stats.Failures++
	}
}

// pick 在同一把锁内完成轮询和半开探测的认领。一次重试只能换到其它实例。
func (c *Client) pick(previous *instance) attempt {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.discoveryErr != nil {
		return attempt{}
	}
	now := time.Now()
	for range c.instances {
		i := c.next % len(c.instances)
		c.next = i + 1
		n := c.instances[i]
		if previous != nil && n.endpoint == previous.endpoint || n.probing || now.Before(n.nextProbe) {
			continue
		}
		n.probing = !n.nextProbe.IsZero()
		c.stats.Attempts++
		if previous != nil {
			c.stats.Retries++
		}
		n.stats.Attempts++
		n.stats.InFlight++
		return attempt{n, n.generation}
	}
	return attempt{}
}

func (c *Client) finish(a attempt, failed, canceled bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := a.node
	n.stats.InFlight--
	if failed && !canceled {
		n.stats.Failures++
	}
	// 熔断前已在途的请求不得抢先关闭熔断器。
	if a.generation != n.generation {
		return
	}
	n.probing = false
	if canceled {
		return
	}
	if !failed {
		n.stats.ConsecutiveFailures = 0
		n.nextProbe = time.Time{}
		return
	}
	n.stats.ConsecutiveFailures++
	if n.stats.ConsecutiveFailures >= c.options.FailureThreshold {
		n.generation++
		n.nextProbe = time.Now().Add(c.options.OpenFor)
	}
}
