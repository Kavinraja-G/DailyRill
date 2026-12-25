package auth

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"strings"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
)

// Passkeys lets people log in with a device that knows them by fingerprint, face
// or PIN. A passkey belongs to one web address, so a fake one cannot ask for it.
type Passkeys struct{ web *webauthn.WebAuthn }

// NewPasskeys returns nil if passkeys cannot work at an address: browsers want
// HTTPS and a name, except on the same machine. An error means the same, for a
// name that is not a full one.
func NewPasskeys(base *url.URL) (*Passkeys, error) {
	if base == nil {
		return nil, nil
	}
	name := base.Hostname()
	if _, err := netip.ParseAddr(name); err == nil || (base.Scheme != "https" && name != "localhost") {
		return nil, nil
	}
	// Browsers leave out the usual port.
	origin := strings.TrimSuffix(base.String(), map[string]string{"https": ":443", "http": ":80"}[base.Scheme])
	yes := true
	web, err := webauthn.New(&webauthn.Config{
		RPID: name, RPDisplayName: "DailyRill", RPOrigins: []string{origin},
		AttestationPreference: protocol.PreferNoAttestation,
		// Some browsers and password managers send extra data. Nothing here uses it.
		ExtensionsUnsolicitedOutputPolicy: protocol.UnsolicitedOutputPolicyIgnore,
		AuthenticatorSelection: protocol.AuthenticatorSelection{
			RequireResidentKey: &yes, ResidentKey: protocol.ResidentKeyRequirementRequired, // so that no username is needed
			UserVerification: protocol.VerificationRequired, // so that it stands for two factors
		},
	})
	if err != nil {
		return nil, fmt.Errorf("passkeys: %w", err)
	}
	return &Passkeys{web}, nil
}

// PasskeyUser is someone who has passkeys or adds one.
type PasskeyUser struct {
	Handle      []byte // random; what passkeys know the user by
	Name        string
	Credentials []string // as FinishAdd and FinishLogin return them
}

func (u PasskeyUser) WebAuthnID() []byte          { return u.Handle }
func (u PasskeyUser) WebAuthnName() string        { return u.Name }
func (u PasskeyUser) WebAuthnDisplayName() string { return u.Name }
func (u PasskeyUser) WebAuthnCredentials() (list []webauthn.Credential) {
	for _, c := range u.Credentials {
		var one webauthn.Credential
		if json.Unmarshal([]byte(c), &one) == nil {
			list = append(list, one)
		}
	}
	return list
}

var ErrPasskey = errors.New("the passkey was not accepted")

// StartAdd returns what the browser needs to make a passkey, and a state for
// FinishAdd that must stay on the server.
func (p *Passkeys) StartAdd(u PasskeyUser) (options any, state string, err error) {
	var have []protocol.CredentialDescriptor
	for _, c := range u.WebAuthnCredentials() {
		have = append(have, c.Descriptor())
	}
	options, session, err := p.web.BeginRegistration(u, webauthn.WithExclusions(have))
	if err != nil {
		return nil, "", err
	}
	return options, encode(session), nil
}

// FinishAdd returns the id of the new passkey, and what to store about it.
func (p *Passkeys) FinishAdd(u PasskeyUser, state string, response []byte) (id []byte, credential string, err error) {
	var session webauthn.SessionData
	if err := json.Unmarshal([]byte(state), &session); err != nil {
		return nil, "", err
	}
	parsed, err := protocol.ParseCredentialCreationResponseBytes(response)
	if err != nil {
		return nil, "", explain(err)
	}
	c, err := p.web.CreateCredential(u, session, parsed)
	if err != nil {
		return nil, "", explain(err)
	}
	if !c.Flags.UserVerified {
		return nil, "", fmt.Errorf("%w: the person was not verified", ErrPasskey)
	}
	return c.ID, encode(c), nil
}

func (p *Passkeys) StartLogin() (options any, state string, err error) {
	options, session, err := p.web.BeginDiscoverableLogin(webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		return nil, "", err
	}
	return options, encode(session), nil
}

// FinishLogin asks find for the user with a passkey, and returns what to store
// about it from now on.
func (p *Passkeys) FinishLogin(state string, response []byte, find func(id []byte) (PasskeyUser, error)) (credential string, err error) {
	var session webauthn.SessionData
	if err := json.Unmarshal([]byte(state), &session); err != nil {
		return "", err
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes(response)
	if err != nil {
		return "", explain(err)
	}
	c, err := p.web.ValidateDiscoverableLogin(func(id, _ []byte) (webauthn.User, error) {
		u, err := find(id) // the library compares the handle with that of the passkey
		if err != nil {
			return nil, err
		}
		return u, nil
	}, session, parsed)
	if err != nil {
		return "", explain(err)
	}
	if !c.Flags.UserVerified {
		return "", fmt.Errorf("%w: the person was not verified", ErrPasskey)
	}
	if c.Authenticator.CloneWarning {
		return "", fmt.Errorf("%w: its counter went backwards, so there may be a copy of it", ErrPasskey)
	}
	return encode(c), nil
}

// explain keeps the details for the log.
func explain(err error) error {
	var p *protocol.Error
	if errors.As(err, &p) && p.DevInfo != "" {
		return fmt.Errorf("%w: %s (%s)", ErrPasskey, p.Details, p.DevInfo)
	}
	return fmt.Errorf("%w: %w", ErrPasskey, err)
}

func encode(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err) // plain data
	}
	return string(b)
}
