//go:build !windows

package app

import "errors"

// canRegisterOrpheus reports whether Cloudy can take over the current user's
// orpheus:// URL protocol handler.
const canRegisterOrpheus = false

func registerOrpheus() error   { return errors.New("not supported") }
func orpheusRegistered() bool  { return false }
func unregisterOrpheus() error { return errors.New("not supported") }
