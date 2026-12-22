//go:build !windows

package license

import "vantare/core/internal/services"

func PrivateACL(string) error                  { return services.ErrUnsupported }
func exclusive(string) (func() error, error)   { return nil, services.ErrUnsupported }
func move(string, string, uint32) error        { return services.ErrUnsupported }
func Protect([]byte, string) ([]byte, error)   { return nil, services.ErrUnsupported }
func Unprotect([]byte, string) ([]byte, error) { return nil, services.ErrUnsupported }
func LegacyFingerprint() (string, error)       { return "", services.ErrUnsupported }
