package session

import (
	"bytes"
	"os"
	"testing"
	"time"

	"github.com/GGP1/kure/config"

	"github.com/awnumar/memguard"
	"github.com/stretchr/testify/assert"
)

func TestSessionCommand(t *testing.T) {
	cases := []struct {
		desc string
		args []string
		cont bool
	}{
		{
			desc: "Session command",
			args: []string{"pwd"},
			cont: true,
		},
		{
			desc: "Non-existent command",
			args: []string{"jump"},
			cont: false,
		},
		{
			desc: "No args",
			args: []string{},
			cont: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.desc, func(t *testing.T) {
			ran := runSessionCommand(tc.args, &timeout{})
			assert.Equal(t, tc.cont, ran)
		})
	}
}

func TestBlockKeepsPasswordSealed(t *testing.T) {
	defer config.Reset()

	password := memguard.NewEnclave([]byte("test"))
	config.Set("auth.password", password)

	in := bytes.NewBufferString("\n")
	out := new(bytes.Buffer)
	p := params{
		in:  in,
		out: out,
	}

	blockFn(p)

	assert.Equal(t, "Press Enter to continue", out.String())

	// The master password must remain encrypted inside the enclave while blocked
	got, ok := config.Get("auth.password").(*memguard.Enclave)
	assert.True(t, ok, "Expected the master password to be stored in an enclave")

	gotBuf, err := got.Open()
	assert.NoError(t, err, "Failed opening the password enclave")
	defer gotBuf.Destroy()

	assert.Equal(t, []byte("test"), gotBuf.Bytes())
}

func TestCommands(t *testing.T) {
	dir, _ := os.Getwd()

	cases := []struct {
		timeout     *timeout
		desc        string
		input       string
		expectedOut string
		expectedErr string
		args        []string
	}{
		{
			desc: "Empty",
			args: []string{""},
		},
		{
			desc:        "block",
			args:        []string{"block"},
			expectedOut: "Press Enter to continue",
			input:       "\n",
		},
		{
			desc: "sleep",
			args: []string{"sleep", "1ns"},
		},
		{
			desc:        "sleep no duration",
			args:        []string{"sleep"},
			expectedErr: "error: invalid duration, use sleep [duration]\n",
		},
		{
			desc:        "sleep invalid duration",
			args:        []string{"sleep", "1", "ns"},
			expectedErr: "error: invalid duration \"1\"\n",
		},
		{
			desc:        "pwd",
			args:        []string{"pwd"},
			expectedOut: dir + "\n",
		},
		{
			desc:        "No timeout",
			args:        []string{"timeout"},
			timeout:     &timeout{duration: 0},
			expectedOut: "The session has no timeout.\n",
		},
		{
			desc:    "ttadd",
			args:    []string{"ttadd", "15s"},
			timeout: &timeout{timer: time.NewTimer(0)},
		},
		{
			desc:        "ttadd no duration",
			args:        []string{"ttadd"},
			expectedErr: "error: invalid duration, use ttadd [duration]\n",
		},
		{
			desc:        "ttadd invalid duration",
			args:        []string{"ttadd", "s"},
			expectedErr: "error: invalid duration \"s\"\n",
		},
		{
			desc:    "ttset",
			args:    []string{"ttset", "15s"},
			timeout: &timeout{timer: time.NewTimer(0)},
		},
		{
			desc:        "ttset no duration",
			args:        []string{"ttset"},
			expectedErr: "error: invalid duration, use ttset [duration]\n",
		},
		{
			desc:        "ttset invalid duration",
			args:        []string{"ttset", "15"},
			expectedErr: "error: invalid duration \"15\"\n",
		},
	}

	for _, tc := range cases {
		t.Run(tc.desc, func(t *testing.T) {
			in, out, outErr := new(bytes.Buffer), new(bytes.Buffer), new(bytes.Buffer)
			in.WriteString(tc.input)

			cmd, ok := commands[tc.args[0]]
			assert.True(t, ok, "Command not found")

			params := params{
				in:      in,
				out:     out,
				outErr:  outErr,
				args:    tc.args[1:],
				timeout: tc.timeout,
			}

			cmd(params)

			if tc.expectedErr != "" {
				gotErr := outErr.String()
				assert.Equal(t, tc.expectedErr, gotErr)
			}
			if tc.expectedOut != "" {
				gotOut := out.String()
				assert.Equal(t, tc.expectedOut, gotOut)
			}
		})
	}
}
