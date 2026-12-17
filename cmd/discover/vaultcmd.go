package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/Venusystem/venus-guard/internal/vault"
)

// runVault manages local vault entries. On Windows the DPAPI vault is bound
// to the account running this command: run it AS THE AGENT SERVICE ACCOUNT or
// the service will not be able to decrypt the entry.
func runVault(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("vault", flag.ContinueOnError)
	fs.SetOutput(stderr)
	path := fs.String("vault", "", "vault file")
	list := fs.Bool("list", false, "list references")
	del := fs.String("delete", "", "delete a reference")
	set := fs.String("set", "", "store a credential under this reference (password read from stdin)")
	user := fs.String("user", "", "username for -set")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *path == "" {
		return errors.New("vault requires -vault")
	}
	store, err := vault.Open(*path)
	if err != nil {
		return err
	}
	switch {
	case *list:
		refs, err := store.List()
		if err != nil {
			return err
		}
		for _, r := range refs {
			fmt.Fprintln(stdout, r)
		}
		return nil
	case *del != "":
		return store.Delete(*del)
	case *set != "":
		if *user == "" {
			return errors.New("-set requires -user")
		}
		if f, ok := stdin.(*os.File); ok {
			if st, err := f.Stat(); err == nil && st.Mode()&os.ModeCharDevice != 0 {
				fmt.Fprintln(stderr, "Password (input is NOT hidden; prefer piping from a secure source):")
			}
		}
		line, err := bufio.NewReader(io.LimitReader(stdin, 4096)).ReadString('\n')
		if err != nil && err != io.EOF {
			return err
		}
		password := strings.TrimRight(line, "\r\n")
		if password == "" {
			return errors.New("empty password")
		}
		if err := store.Put(*set, vault.Credential{Username: *user, Password: password}); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "stored %s (scheme %s)\n", *set, vault.DefaultScheme)
		return nil
	}
	return errors.New("specify -list, -delete or -set")
}
