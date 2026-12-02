package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

var invalidCode = errors.New("invalid code")

type transit struct {
	address, tokenFile string
	client             *http.Client
	keys               sync.Map
}

func (v *transit) call(ctx context.Context, method, path string, input, result any) error {
	token, err := os.ReadFile(v.tokenFile)
	if err != nil {
		return err
	}
	var body bytes.Buffer
	if input != nil {
		if err := json.NewEncoder(&body).Encode(input); err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(v.address, "/")+"/v1/transit/"+path, &body)
	if err != nil {
		return err
	}
	req.Header.Set("X-Vault-Token", strings.TrimSpace(string(token)))
	req.Header.Set("Content-Type", "application/json")
	resp, err := v.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("vault returned %d", resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(result)
}
func (v *transit) sign(ctx context.Context, id, meeting uuid.UUID, ends time.Time) (string, error) {
	payload := id.String() + "|" + meeting.String() + "|" + ends.UTC().Format(time.RFC3339Nano)
	var reply struct{ Data struct{ Signature string } }
	err := v.call(ctx, "POST", "sign/ticket-signing", map[string]string{"input": base64.StdEncoding.EncodeToString([]byte(payload))}, &reply)
	if err != nil {
		return "", err
	}
	code := payload + "|" + reply.Data.Signature
	if _, _, _, err := v.verify(ctx, code); err != nil {
		return "", err
	}
	return code, nil
}
func (v *transit) verify(ctx context.Context, code string) (id, meeting uuid.UUID, ends time.Time, err error) {
	parts := strings.Split(code, "|")
	if len(parts) != 4 {
		return id, meeting, ends, invalidCode
	}
	id, err = uuid.Parse(parts[0])
	if err != nil {
		return id, meeting, ends, invalidCode
	}
	meeting, err = uuid.Parse(parts[1])
	if err != nil {
		return id, meeting, ends, invalidCode
	}
	ends, err = time.Parse(time.RFC3339Nano, parts[2])
	if err != nil {
		return id, meeting, ends, invalidCode
	}
	signature := strings.Split(parts[3], ":")
	if len(signature) != 3 || signature[0] != "vault" || !strings.HasPrefix(signature[1], "v") {
		return id, meeting, ends, invalidCode
	}
	version := strings.TrimPrefix(signature[1], "v")
	n, e := strconv.Atoi(version)
	if e != nil || n < 1 || strconv.Itoa(n) != version {
		return id, meeting, ends, invalidCode
	}
	raw, e := base64.StdEncoding.DecodeString(signature[2])
	if e != nil || len(raw) != ed25519.SignatureSize {
		return id, meeting, ends, invalidCode
	}
	key, ok := v.keys.Load(version)
	if !ok {
		var reply struct {
			Data struct {
				Keys map[string]struct {
					PublicKey string `json:"public_key"`
				}
			}
		}
		if err := v.call(ctx, "GET", "keys/ticket-signing", nil, &reply); err != nil {
			return id, meeting, ends, err
		}
		for version, item := range reply.Data.Keys {
			public, err := base64.StdEncoding.DecodeString(item.PublicKey)
			if err != nil || len(public) != ed25519.PublicKeySize {
				return id, meeting, ends, errors.New("invalid transit public key")
			}
			v.keys.Store(version, ed25519.PublicKey(public))
		}
		key, ok = v.keys.Load(version)
		if !ok {
			return id, meeting, ends, invalidCode
		}
	}
	if !ed25519.Verify(key.(ed25519.PublicKey), []byte(strings.Join(parts[:3], "|")), raw) {
		return id, meeting, ends, invalidCode
	}
	return id, meeting, ends, nil
}
