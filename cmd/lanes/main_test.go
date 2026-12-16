package main

import (
	"testing"

	"github.com/gentoomaniac/lanes/pkg/dbtest"
)

func TestMain(m *testing.M) { dbtest.Run(m) }
