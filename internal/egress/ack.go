package egress

import (
	"context"
	"net"
	"strconv"
	"time"
)

const (
	// probeSlots 同一出口上同时进行的端口连接数，与直连扫描相同。许多代理限制并发连接，超出的会被拒绝或断开，看起来与端口关闭无异。
	probeSlots = 5
	// minControlWait 与 maxControlWait 限定等待对照端口的时间，其间取代理刚才应答耗时的两倍。
	minControlWait = 300 * time.Millisecond
	maxControlWait = 3 * time.Second
	// controlPause 两轮对照的间隔，让代理的短暂故障过去，也让限制连接频率的代理恢复；否则它可能每轮恰好只受理最后的端口。
	controlPause = 500 * time.Millisecond
	// controlRounds 最多对照的轮数，其中 agreedRounds 轮结果一致才认定代理如实应答；它对多数主机抢先应答时，每一轮都须一致。
	controlRounds = 4
	agreedRounds  = 2
	// settledHosts 如实应答的主机比抢先应答的多出这么多台后，认定代理可信，每台只用一个对照。
	settledHosts = 3
)

// controlPorts 各轮使用的对照端口：没有登记的服务，也不在各系统默认的临时端口范围内，正常主机不会在此监听。
var controlPorts = [...][2]int{{27319, 28457}, {23917, 29381}}

// ackVerdict 代理对一台主机应答成功能说明什么。
type ackVerdict uint8

const (
	unproven ackVerdict = iota // 没有结论，应答成功不能证明端口开放
	genuine                    // 代理连通目标后才应答
	eager                      // 代理对不可能开放的端口也应答成功
)

// ackCheck 一台主机的对照，done 关闭后 verdict 不再变化。
type ackCheck struct {
	done    chan struct{}
	verdict ackVerdict
}

// ProbePort 连接端口后即断开，timeout 不含排队时间。proven 为真表示端口开放，err 是连接失败的原因；两者皆无时，
// 代理的答复不能说明端口的状态，须另行核实。未设置出口时直连，连接成功即为开放。
//
// sing-box、Clash、Xray 等客户端不等连通目标就应答，连不可能开放的对照端口也会成功。代理可能按目标分流，因此逐台主机对照，
// 每台在任务内只做一次。
func (r *Route) ProbePort(ctx context.Context, host string, port int, timeout time.Duration) (proven bool, err error) {
	if r == nil {
		_, err := r.reach(ctx, host, port, timeout)
		return err == nil, err
	}
	if r.isEager(host) {
		return false, nil // 再单独连接端口没有意义，只会给代理增加负担
	}
	check, err := r.tryPort(ctx, host, port, timeout)
	if check != nil {
		select {
		case <-check.done:
		case <-ctx.Done():
			return false, ctx.Err()
		}
	}
	switch {
	case r.isEager(host):
		return false, nil // 代理没有连接目标，即使拒绝也只说明它自身繁忙
	case err != nil:
		return false, err
	case check.verdict == genuine:
		return true, nil
	}
	return false, ctx.Err()
}

// tryPort 占用一个名额连接端口，并返回该主机的对照，尚无对照时为 nil。首个应答成功的端口沿用名额完成对照，
// 不必重新排队，也不增加并发。
func (r *Route) tryPort(ctx context.Context, host string, port int, timeout time.Duration) (*ackCheck, error) {
	gate := r.probeGate()
	select {
	case gate <- struct{}{}:
		defer func() { <-gate }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	began := time.Now()
	_, err := r.reach(ctx, host, port, timeout)
	check, isNew := r.ackCheck(host, err == nil)
	if isNew {
		r.conclude(ctx, host, check, r.compare(ctx, host, port, time.Since(began)))
	}
	return check, err
}

// reach 连接端口后即断开，返回代理应答对应的状态码。
func (r *Route) reach(ctx context.Context, host string, port int, timeout time.Duration) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	conn, status, err := r.dial(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err == nil {
		conn.Close()
	}
	return status, err
}

// compare 交替连接对照端口与刚才应答成功的 port，took 是那次应答的耗时。对照连不通而 port 仍能连通，才说明代理如实应答；
// 两者都连不通只说明代理或目标此刻不稳定，稍后再比。
func (r *Route) compare(ctx context.Context, host string, port int, took time.Duration) ackVerdict {
	wait := min(max(2*took, minControlWait), maxControlWait)
	lean := r.leaning()
	needed := agreedRounds
	if lean < 0 {
		needed = controlRounds
	}
	for round := range controlRounds {
		if round > 0 {
			select {
			case <-time.After(controlPause):
			case <-ctx.Done():
				return unproven
			}
		}
		for _, control := range controlPorts[round%len(controlPorts)] {
			status, err := r.reach(ctx, host, control, wait)
			switch {
			case err == nil:
				return eager
			case lean >= settledHosts:
				return genuine
			case status/100 == 4:
				return unproven // 代理按策略拒绝，没有去连接目标
			}
		}
		if _, err := r.reach(ctx, host, port, wait); err == nil {
			needed--
		}
		if needed == 0 {
			return genuine
		}
	}
	return unproven
}

// Trusted 报告是否已有足够多的主机表明代理连通目标后才应答，此后应答所有端口的是主机或它前面的网络设备；未设置出口时恒为真。
func (r *Route) Trusted() bool {
	return r == nil || r.leaning() >= settledHosts
}

func (r *Route) leaning() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.lean
}

func (r *Route) probeGate() chan struct{} {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.probes == nil {
		r.probes = make(chan struct{}, probeSlots)
	}
	return r.probes
}

// isEager 报告代理是否不等连通就应答 host 的端口。它对多数主机如实应答时，多半是这台主机前的防火墙代为应答所有端口，
// 不算抢先应答：成功仍须核实，拒绝可以采信。
func (r *Route) isEager(host string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	check, ok := r.acks[host]
	return ok && check.verdict == eager && r.lean < 0
}

// ackCheck 返回主机的对照；没有时，create 为真则新建，由调用方完成。
func (r *Route) ackCheck(host string, create bool) (check *ackCheck, isNew bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if check, ok := r.acks[host]; ok || !create {
		return check, false
	}
	if r.acks == nil {
		r.acks = map[string]*ackCheck{}
	}
	check = &ackCheck{done: make(chan struct{})}
	r.acks[host] = check
	return check, true
}

// conclude 留存对照结论；被中断的不留存，之后的阶段可以重新对照。
func (r *Route) conclude(ctx context.Context, host string, check *ackCheck, verdict ackVerdict) {
	r.mu.Lock()
	defer r.mu.Unlock()
	defer close(check.done)
	if ctx.Err() != nil {
		delete(r.acks, host)
		return
	}
	check.verdict = verdict
	switch verdict {
	case genuine:
		r.lean++
	case eager:
		r.lean--
	}
}
