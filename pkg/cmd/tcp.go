// Copyright (c) 2025-2026 HP Development Company, L.P.
// SPDX-License-Identifier: MIT

package cmd

import (
	"fmt"
	"net"

	"github.com/hpinc/tcli/internal/retry"
)

type TcpCommand struct {
	CmdBase
}

func init() {
	RegisterCommand("tcp", &TcpCommand{})
}

func (c *TcpCommand) Init(p *ParseResult) Command {
	k := TcpCommand{}
	k.InitBase(p, k.doTcpRetry)
	return &k
}

func (c *TcpCommand) doTcpRetry() error {
	addr := fmt.Sprintf("%s", c.global.Server)
	log.Debugf("Connecting to %s\n", addr)
	strategy, err := retry.Compile(c.global.RetryStrategy)
	if err != nil {
		return err
	}
	try := connect(c.global.Scheme, addr)
	schedule := strategy.Start(c.global.RetryCount)
	for !try() {
		wait, again, err := schedule.Next(nil)
		if err != nil {
			return err
		}
		if !again {
			// Exhausting retries is logged but not an error, as before.
			log.Debugf("Could not connect to %s after %d attempt(s)\n", addr, schedule.Attempt()+1)
			return nil
		}
		log.Debugf("Waiting %v..", wait)
		if err := retry.Wait(wait, c.stop); err != nil {
			return err
		}
	}
	return nil
}

func connect(scheme, addr string) func() bool {
	return func() bool {
		conn, err := net.Dial(scheme, addr)
		if err != nil {
			return false
		}
		defer closeConnection(conn)
		return true
	}
}

func closeConnection(c net.Conn) {
	if c != nil {
		if err := c.Close(); err != nil {
			log.Error("Error closing tcp conn: ", err)
		}
	}
}
