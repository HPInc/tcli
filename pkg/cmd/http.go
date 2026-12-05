// Copyright (c) 2025-2026 HP Development Company, L.P.
// SPDX-License-Identifier: MIT

package cmd

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"strconv"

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
	k.InitBase(p, k.http)
	k.supportsValidation = true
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
	if p.Global.Validate != "" {
		validate, err := compileResponseValidator(p.Global.Validate)
		if err != nil {
			return err
		}
		client.Validate = validate
		client.Stop = c.Stop()
	}
	resp, resultErr := client.Do(req)
	if resultErr != nil && (resp == nil || client.Validate == nil) {
		log.Errorf("Response error: %v\n", resultErr)
		return resultErr
	}
	if err := showResult(resp, p, resultErr); err != nil {
		return err
	}
	if client.Validate != nil {
		return nil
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

func showResult(r *http.Response, p *ParseResult, resultErr error) error {
	if r == nil || r.Body == nil {
		return resultErr
	}
	defer utils.CloseBodyReader(r.Body)
	body, err := io.ReadAll(r.Body)
	if err != nil && resultErr == nil {
		log.Errorf("Read error: %v\n", err)
		return err
	}
	if err == nil {
		log.HttpResponse(r, body)
	}
	return writeResult(body, p, resultErr)
}

func getData(body string) io.Reader {
	if body != "" {
		return bytes.NewBuffer([]byte(body))
	}
	return nil
}
