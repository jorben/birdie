// Ported from magpie (https://github.com/yetone/magpie, MIT License,
// Copyright (c) 2026 yetone). See THIRD_PARTY_NOTICES.

package filelock

import (
	"testing"

	"github.com/jorben/birdie/internal/x/testenv"
)

// The tests run in a home of their own, never the user's real files.
func TestMain(m *testing.M) { testenv.Main(m) }
