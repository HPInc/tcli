// Copyright (c) 2025-2026 HP Development Company, L.P.
// SPDX-License-Identifier: MIT

package cmd

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"strconv"

	"github.com/hpinc/tcli/internal/retry"
	"github.com/hpinc/tcli/pkg/common"
	"github.com/hpinc/tcli/pkg/utils"
)

const IgnoreError = -1

type HttpCommand struct {
	CmdBase
}

func init() {
	RegisterCommand("http", &HttpCommand{})
}

func (c *HttpCommand) Init(p *ParseResult) Command {
	k := HttpCommand{}
	k.initValidating(p, k.http)
	return &k
}

func (c *HttpCommand) http() error {
	p := c.p
	result, err := p.getParamValues()
	if err != nil {
		return err
	}

	url := fmt.Sprintf("%s://%s%s%s", p.Global.Scheme, p.Global.Server,
		p.Global.BasePath, result.path)

	req, err := http.NewRequest(
		p.Method.MethodName,
		url,
		getData(result.body))
	if err != nil {
		log.Errorf("Request error: %v\n", err)
		return err
	}
	req.Header = result.headers
	if len(*result.urlValues) > 0 {
		req.URL.RawQuery = result.urlValues.Encode()
	}
	for _, m := range p.Method.Consumes {
		req.Header.Add("Content-Type", m)
	}
	// assumes oauth2 and populates authorization header
	// if security is reported.
	if _, ok := p.Values[JwtParam]; ok {
		utils.AddAuthorizationHeader(req, *p.Values[JwtParam])
	}

	client := utils.RetriableClient(int64(p.Global.RetryCount))
	client.Stop = c.Stop()
	if client.Strategy, err = retry.Compile(p.Global.RetryStrategy); err != nil {
		return err
	}
	if p.Global.Validate != "" {
		if client.Validate, err = compileResponseValidator(p.Global.Validate, p.Values); err != nil {
			return err
		}
	}
	resp, err := client.Do(req)
	if resp == nil {
		log.Errorf("Response error: %v\n", err)
		return err
	}
	defer utils.CloseBodyReader(resp.Body)
	body, readErr := io.ReadAll(resp.Body)
	if readErr == nil {
		log.HttpResponse(resp, body)
	}
	if err != nil {
		return rejectResult(body, err)
	}
	if readErr != nil {
		log.Errorf("Read error: %v\n", readErr)
		return readErr
	}
	if err := writeResult(body, p); err != nil {
		return err
	}
	if client.Validate != nil {
		return nil // validation decides success instead of -status_code
	}
	// check if the status code matches expected
	// this is normally 200 but can be overridden
	code, err := strconv.Atoi(*p.Values[StatusParam])
	if err != nil {
		code = 200
	}
	if resp.StatusCode != code {
		log.Errorf("StatusCode: %d, Expected: %d",
			resp.StatusCode, code)
		if !p.Global.IgnoreError {
			return common.ErrUnexpectedStatus
		}
	}
	return nil
}

func getData(body string) io.Reader {
	if body != "" {
		return bytes.NewBuffer([]byte(body))
	}
	return nil
}
