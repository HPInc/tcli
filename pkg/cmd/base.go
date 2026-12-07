// Copyright (c) 2025-2026 HP Development Company, L.P.
// SPDX-License-Identifier: MIT

package cmd

type CmdBase struct {
	p                  *ParseResult
	global             *GlobalResult
	runFunc            fnRun
	supportsValidation bool
	stop               <-chan struct{} // closed when another job has failed
}

// InitBase initializes a CmdBase from outside this package. Custom Command
// implementations registered via RegisterCommand should call this from
// their Init method instead of reimplementing CmdBase's plumbing:
//
//	func (c *MyCommand) Init(p *cmd.ParseResult) cmd.Command {
//	    k := MyCommand{}
//	    k.InitBase(p, k.run)
//	    return &k
//	}
func (c *CmdBase) InitBase(p *ParseResult, f func() error) {
	c.p = p
	c.global = p.Global
	c.runFunc = f
}

// InitResult registers a command that returns the raw result of one attempt.
// Results are JSON bytes or text; tcli handles validation, retry, and output.
// Retry may invoke f more than once, so extension authors should document
// side effects and callers should consider idempotency.
func (c *CmdBase) InitResult(p *ParseResult, f func() ([]byte, error)) {
	c.initValidating(p, func() error {
		return c.runResult(f)
	})
}

// initValidating is InitBase for a command whose run honours -validate.
func (c *CmdBase) initValidating(p *ParseResult, f func() error) {
	c.InitBase(p, f)
	c.supportsValidation = true
}

// Params returns the parsed parameter values for this command, so external
// Command implementations can read parameters without needing direct
// access to CmdBase's unexported fields.
func (c *CmdBase) Params() *ParseResult {
	return c.p
}

// Stop returns a channel that is closed once another job in the run has
// failed. Long running commands, such as ones that retry, should give up
// when it closes. It is nil (never closes) outside an Environment.
func (c *CmdBase) Stop() <-chan struct{} {
	return c.stop
}

// Global returns the parsed global flag values for this command.
func (c *CmdBase) Global() *GlobalResult {
	return c.global
}

func (c *CmdBase) GetBase() *CmdBase {
	return c
}

func (c *CmdBase) Execute() error {
	return nil
}
