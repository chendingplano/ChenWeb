package cloudfiles

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/chendingplano/shared/go/api/ApiTypes"
)

// Devices (openspec cloud-file-sync-service, file-sync-devices). A driver opens the authorize page
// in the browser with a local port, a state and a PKCE challenge; the signed-in user approves and
// the browser is sent to http://127.0.0.1:<port>/callback with a one-time code. The driver trades
// the code and its verifier for a device key. Codes and keys are random and only their sha256 is
// kept.

const (
	codeTTL          = 5 * time.Minute
	deviceKeyPrefix  = "sfk_"
	maxDeviceName    = 100
	maxDeviceOS      = 50
	touchEvery       = time.Minute
	deviceCallbackAt = "/callback"
)

var (
	// A PKCE S256 challenge is the unpadded base64url form of a sha256 sum: 43 characters.
	challengePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
	// RFC 7636: a verifier is 43 to 128 unreserved characters.
	verifierPattern = regexp.MustCompile(`^[A-Za-z0-9._~-]{43,128}$`)
	statePattern    = regexp.MustCompile(`^[A-Za-z0-9._~-]{1,200}$`)
	tokenPattern    = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
)

// randomToken returns 32 random bytes in unpadded base64url.
func randomToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func hashSecret(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// DeviceApproval is what ApproveDevice returns: the address on the user's computer that the
// browser goes to next, or, in code mode, the one-time code for the page to show.
type DeviceApproval struct {
	Redirect string `json:"redirect,omitempty"`
	Code     string `json:"code,omitempty"`
}

// ApproveDevice makes a one-time code for a driver the caller approved. With a port and a state
// it returns the address on the caller's own computer that the browser goes to next. With
// neither (code mode, for a driver whose browser is on another computer) it returns the code,
// which the page shows and the user copies into the driver; the PKCE challenge binds it to that
// driver either way.
func (s *Service) ApproveDevice(ctx context.Context, c Caller, port int, state, challenge string) (DeviceApproval, *apiError) {
	if err := s.syncReady(); err != nil {
		return DeviceApproval{}, err
	}
	codeMode := port == 0 && state == ""
	if !codeMode {
		if port < 1024 || port > 65535 {
			return DeviceApproval{}, badRequest("device_port_invalid", "The sync program's port is not valid", "MID-20261207-78")
		}
		if !statePattern.MatchString(state) {
			return DeviceApproval{}, badRequest("device_state_invalid", "The sync program's state is not valid", "MID-20261207-81")
		}
	}
	if !challengePattern.MatchString(challenge) {
		return DeviceApproval{}, badRequest("device_challenge_invalid", "The sync program's challenge is not valid", "MID-20261207-85")
	}
	code, err := randomToken()
	if err != nil {
		return DeviceApproval{}, fail(500, "internal", "A sign-in code could not be made", "MID-20261207-89")
	}
	if err := s.SyncData.SaveCode(ctx, SignInCode{UserID: c.UserID, CodeHash: hashSecret(code), Challenge: challenge,
		ExpiresAt: s.now().Add(codeTTL)}); err != nil {
		s.syncLogError("sign-in code not saved", "MID-20261207-93", "user", c.UserID, "error", err)
		return DeviceApproval{}, fail(500, "internal", "The sign-in code could not be saved", "MID-20261207-94")
	}
	if codeMode {
		return DeviceApproval{Code: code}, nil
	}
	q := url.Values{"code": {code}, "state": {state}}
	return DeviceApproval{Redirect: "http://127.0.0.1:" + strconv.Itoa(port) + deviceCallbackAt + "?" + q.Encode()}, nil
}

// NewDevice is what ExchangeCode returns: the key, shown this once, and the device.
type NewDevice struct {
	Key    string `json:"key"`
	Device Device `json:"device"`
}

// ExchangeCode trades a one-time code and the driver's verifier for a device key. A code works
// once: a wrong verifier uses it up too.
func (s *Service) ExchangeCode(ctx context.Context, code, verifier, name, osName string) (*NewDevice, *apiError) {
	if err := s.syncReady(); err != nil {
		return nil, err
	}
	name, osName, nerr := deviceNaming(name, osName)
	if nerr != nil {
		return nil, nerr
	}
	refused := fail(http.StatusUnauthorized, "code_refused", "The sign-in code is not valid, was already used or has expired; sign in again", "MID-20261207-19")
	if !tokenPattern.MatchString(code) || !verifierPattern.MatchString(verifier) {
		s.deviceRefused(ctx, "", 0, "code or verifier malformed")
		return nil, refused
	}
	rec, ok, err := s.SyncData.UseCode(ctx, hashSecret(code), s.now())
	if err != nil {
		s.syncLogError("sign-in code not read", "MID-20261207-26", "error", err)
		return nil, fail(500, "internal", "The sign-in code could not be checked", "MID-20261207-27")
	}
	if !ok {
		s.deviceRefused(ctx, "", 0, "code unknown, used or expired")
		return nil, refused
	}
	sum := sha256.Sum256([]byte(verifier))
	if subtle.ConstantTimeCompare([]byte(base64.RawURLEncoding.EncodeToString(sum[:])), []byte(rec.Challenge)) != 1 {
		s.deviceRefused(ctx, rec.UserID, 0, "verifier does not match the challenge")
		return nil, refused
	}
	return s.issueDevice(ctx, rec.UserID, name, osName)
}

// deviceNaming checks and trims the name and system a driver gives for its device.
func deviceNaming(name, osName string) (string, string, *apiError) {
	name, osName = strings.TrimSpace(name), strings.TrimSpace(osName)
	if name == "" || utf8.RuneCountInString(name) > maxDeviceName {
		return "", "", badRequest("device_name_invalid", "Give the device a name of at most 100 characters", "MID-20261207-45")
	}
	if utf8.RuneCountInString(osName) > maxDeviceOS {
		return "", "", badRequest("device_os_invalid", "The device's system name is too long", "MID-20261207-48")
	}
	return name, osName, nil
}

// issueDevice makes a device for a user who has proved who they are, with a new random key that
// is returned this once and stored only as its hash.
func (s *Service) issueDevice(ctx context.Context, userID, name, osName string) (*NewDevice, *apiError) {
	token, rerr := randomToken()
	if rerr != nil {
		return nil, fail(500, "internal", "A device key could not be made", "MID-20261207-58")
	}
	key := deviceKeyPrefix + token
	d, err := s.SyncData.CreateDevice(ctx, Device{UserID: userID, Name: name, OS: osName, KeyHash: hashSecret(key)})
	if err != nil {
		s.syncLogError("device not saved", "MID-20261207-63", "user", userID, "error", err)
		return nil, fail(500, "internal", "The device could not be saved", "MID-20261207-64")
	}
	s.deviceEvent(ctx, d.UserID, d.ID, EventSignIn, "")
	if s.Logger != nil {
		s.Logger.Info("sync device signed in", "user", d.UserID, "device", d.ID, "name", d.Name, "os", d.OS, "loc", "MID-20261207-68")
	}
	return &NewDevice{Key: key, Device: d}, nil
}

// DeviceForKey finds the device of a key taken from a request header, and notes when it was last
// seen (at most once a minute).
func (s *Service) DeviceForKey(ctx context.Context, key string) (Device, *apiError) {
	if err := s.syncReady(); err != nil {
		return Device{}, err
	}
	refused := fail(http.StatusUnauthorized, "device_key_refused", "The device key is not valid; sign the device in again", "MID-20261207-79")
	if !strings.HasPrefix(key, deviceKeyPrefix) || !tokenPattern.MatchString(strings.TrimPrefix(key, deviceKeyPrefix)) {
		s.deviceRefused(ctx, "", 0, "device key missing or malformed")
		return Device{}, refused
	}
	d, ok, err := s.SyncData.DeviceByKeyHash(ctx, hashSecret(key))
	if err != nil {
		s.syncLogError("device not read", "MID-20261207-86", "error", err)
		return Device{}, fail(500, "internal", "The device could not be checked", "MID-20261207-87")
	}
	if !ok {
		s.deviceRefused(ctx, "", 0, "device key unknown")
		return Device{}, refused
	}
	if now := s.now(); now.Sub(d.LastSeenAt) >= touchEvery {
		if err := s.SyncData.TouchDevice(ctx, d.ID, now); err != nil {
			s.syncLogError("device last-seen time not saved", "MID-20261207-95", "device", d.ID, "error", err)
		}
		d.LastSeenAt = now
	}
	return d, nil
}

// Devices lists the caller's devices.
func (s *Service) Devices(ctx context.Context, c Caller) ([]Device, *apiError) {
	if err := s.syncReady(); err != nil {
		return nil, err
	}
	list, err := s.SyncData.ListDevices(ctx, c.UserID)
	if err != nil {
		s.syncLogError("devices not listed", "MID-20261207-09", "user", c.UserID, "error", err)
		return nil, fail(500, "internal", "The devices could not be listed", "MID-20261207-10")
	}
	return list, nil
}

// RemoveDevice removes one of the caller's devices: its key stops working at once and its event
// stream is told to close.
func (s *Service) RemoveDevice(ctx context.Context, c Caller, id int64) *apiError {
	if err := s.syncReady(); err != nil {
		return err
	}
	ok, err := s.SyncData.DeleteDevice(ctx, c.UserID, id)
	if err != nil {
		s.syncLogError("device not removed", "MID-20261207-23", "user", c.UserID, "device", id, "error", err)
		return fail(500, "internal", "The device could not be removed", "MID-20261207-24")
	}
	if !ok {
		return fail(http.StatusNotFound, "device_not_found", "No such device", "MID-20261207-27")
	}
	s.Hub.Publish(Notice{Kind: NoticeDeviceRemoved, UserID: c.UserID, DeviceID: id})
	s.deviceEvent(ctx, c.UserID, id, EventDeviceGone, "")
	if s.Logger != nil {
		s.Logger.Info("sync device removed", "user", c.UserID, "device", id, "loc", "MID-20261207-32")
	}
	return nil
}

// CallerForDevice builds the device's caller from its user's current account, so a role taken
// away after the device signed in no longer counts.
func (s *Service) CallerForDevice(ctx context.Context, d Device, user *ApiTypes.UserInfo, validRoles []string) (Caller, *apiError) {
	if user == nil || (user.UserStatus != "" && user.UserStatus != "active") {
		s.deviceRefused(ctx, d.UserID, d.ID, "user not found or not active")
		return Caller{}, fail(http.StatusUnauthorized, "device_user_inactive", "The device's account is not active", "MID-20261207-42")
	}
	return callerFromUser(user, validRoles), nil
}

func (s *Service) deviceEvent(ctx context.Context, userID string, deviceID int64, kind, reason string) {
	if _, err := s.SyncData.InsertEvent(ctx, SyncEvent{UserID: userID, DeviceID: deviceID, Kind: kind, Source: SourceDevice, Reason: reason}); err != nil {
		s.syncLogError("sync history event not recorded", "MID-20261207-49", "user", userID, "device", deviceID, "kind", kind, "error", err)
	}
}

// deviceRefused logs and records a refused sign-in or key. It never names the code or key.
func (s *Service) deviceRefused(ctx context.Context, userID string, deviceID int64, reason string) {
	if s.Logger != nil {
		s.Logger.Warn("sync device refused", "user", userID, "device", deviceID, "reason", reason, "loc", "MID-20261207-56")
	}
	s.deviceEvent(ctx, userID, deviceID, EventRefused, reason)
}
