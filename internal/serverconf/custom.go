package serverconf

import (
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// Custom lines: directives of a server.conf that run or load something of the
// admin's own. In a group a member takes them over only when its own settings
// allow it, because the main server then decides what runs there.
//
// OpenVPN reads a directive in more than one spelling (--name, "name",
// setenv opt name), so lines are read here the way OpenVPN does.

// scripts are the directives whose first argument is a command.
var scripts = map[string]bool{
	"up": true, "down": true, "route-up": true, "route-pre-down": true, "ipchange": true,
	"client-connect": true, "client-disconnect": true, "learn-address": true, "tls-verify": true,
	"client-crresponse": true, "tls-crypt-v2-verify": true, "auth-user-pass-verify": true,
	"dns-updown": true, "iproute": true,
}

// loads are the directives that load code or more settings from a file.
var loads = map[string]bool{"plugin": true, "config": true, "pkcs11-providers": true, "engine": true, "providers": true}

var errOpenQuote = errors.New("a quote is not closed")

// words splits a line like OpenVPN: quotes, backslashes, and comments.
func words(s string) ([]string, error) {
	var out []string
	var cur strings.Builder
	const (
		between = iota
		plain
		double
		single
	)
	state, escaped := between, false
	end := func() { out = append(out, cur.String()); cur.Reset(); state = between }
	for _, c := range []byte(s) {
		space := c == ' ' || c >= '\t' && c <= '\r'
		switch {
		case escaped:
			escaped = false
			if state == between {
				state = plain
			}
			cur.WriteByte(c)
		case c == '\\' && state != single:
			escaped = true
		case state == between && space:
		case state == between && (c == '#' || c == ';'):
			return out, nil
		case state == between && c == '"':
			state = double
		case state == between && c == '\'':
			state = single
		case state == between:
			state = plain
			cur.WriteByte(c)
		case state == plain && space, state == double && c == '"', state == single && c == '\'':
			end()
		default:
			cur.WriteByte(c)
		}
	}
	if state == double || state == single || escaped {
		return nil, errOpenQuote
	}
	if state == plain {
		end()
	}
	return out, nil
}

// directive is a line's directive and its arguments, whatever its spelling.
func directive(text string) (name string, args []string, err error) {
	w, err := words(strings.TrimPrefix(text, "\ufeff"))
	if err != nil || len(w) == 0 {
		return "", nil, err
	}
	bare := func(s string) string {
		if len(s) > 2 {
			return strings.TrimPrefix(s, "--")
		}
		return s
	}
	name = bare(w[0])
	for name == "setenv" && len(w) > 2 && w[1] == "opt" {
		w = w[2:]
		name = bare(w[0])
	}
	return name, w[1:], nil
}

// Directives calls fn for every active line of raw outside inline blocks.
func Directives(raw string, fn func(name string, args []string)) {
	block := ""
	for _, t := range strings.Split(raw, "\n") {
		s := strings.TrimSpace(t)
		if block != "" {
			if s == "</"+block+">" {
				block = ""
			}
			continue
		}
		if len(s) > 2 && s[0] == '<' && s[1] != '/' && s[len(s)-1] == '>' {
			block = s[1 : len(s)-1]
			continue
		}
		if name, args, err := directive(t); err == nil && name != "" {
			fn(name, args)
		}
	}
}

// isCustom reports whether a directive runs or loads something of the
// admin's own. Engines and providers are custom when they name a file.
func isCustom(name string, args []string) bool {
	switch name {
	case "engine", "providers":
		return strings.Contains(strings.Join(args, " "), "/")
	case "dns-updown":
		return first(args) != "disable" && first(args) != "force"
	case "auth-user-pass-verify":
		return !ownVerify(args)
	}
	return scripts[name] || loads[name]
}

// ownVerify: the command is trapdoor's two-factor check.
func ownVerify(args []string) bool {
	cmd, err := words(first(args))
	return err == nil && len(cmd) > 1 && cmd[1] == "auth-verify"
}

// interpreters run the file that is their first argument.
var interpreters = map[string]bool{"sh": true, "bash": true, "ash": true, "dash": true, "env": true,
	"python": true, "python3": true, "perl": true, "ruby": true, "node": true}

// Need is a file a custom line names, or something else such a line needs
// (no Path). Problem is empty when it is there and can be used.
type Need struct {
	Name    string // the directive
	Path    string // as server.conf has it
	Problem string
}

// HasCustom reports whether raw has a line that runs or loads something of
// the admin's own.
func HasCustom(raw string) bool {
	found := false
	Directives(raw, func(name string, args []string) { found = found || isCustom(name, args) })
	return found
}

// CheckCustom says what the custom lines of raw need and this machine does
// not have.
func CheckCustom(raw, dir string) []string {
	var out []string
	for _, n := range Needs(raw, dir) {
		if n.Problem != "" {
			out = append(out, n.Name+": "+n.Problem)
		}
	}
	return out
}

// Needs lists what the custom lines of raw need: each file must be there, and
// the scripts must be executable for the user OpenVPN changes to. dir is the
// directory OpenVPN runs in.
func Needs(raw, dir string) []Need {
	var out []Need
	add := func(name, path, format string, a ...any) {
		out = append(out, Need{Name: name, Path: path, Problem: fmt.Sprintf(format, a...)})
	}
	who := runsAs(raw)
	custom, chroot, script, level := false, false, "", 1 // OpenVPN's default runs no scripts
	abs := func(p string) string {
		if filepath.IsAbs(p) {
			return p
		}
		return filepath.Join(dir, p)
	}
	exists := func(name, p string) bool {
		fi, err := os.Stat(abs(p))
		switch {
		case err != nil:
			add(name, p, "%s is missing on this node", p)
		case !fi.Mode().IsRegular():
			add(name, p, "%s is not a file", p)
		default:
			out = append(out, Need{Name: name, Path: p})
			return true
		}
		return false
	}
	Directives(raw, func(name string, args []string) {
		chroot = chroot || name == "chroot"
		if name == "script-security" {
			level, _ = strconv.Atoi(first(args))
		}
		if name == "ifconfig-pool-persist" && len(args) > 0 { // OpenVPN writes it: only its folder must be there
			if fi, err := os.Stat(filepath.Dir(abs(args[0]))); err != nil || !fi.IsDir() {
				add(name, args[0], "the folder of %s is missing on this node", args[0])
			}
		}
		if !isCustom(name, args) {
			return
		}
		custom = true
		switch {
		case scripts[name]:
			script = name
			cmd, err := words(first(args))
			if err != nil || len(cmd) == 0 {
				add(name, "", "the command cannot be read")
				return
			}
			if !exists(name, cmd[0]) {
				return
			}
			if why := who.cannotRun(abs(cmd[0])); why != "" {
				out[len(out)-1].Problem = why
			}
			if interpreters[filepath.Base(cmd[0])] {
				for _, a := range cmd[1:] {
					if strings.Contains(a, "/") && !strings.HasPrefix(a, "-") {
						exists(name, a)
						break
					}
				}
			}
		case len(args) == 0:
			add(name, "", "names no file")
		case name == "plugin" && !filepath.IsAbs(first(args)) && !strings.HasPrefix(first(args), "."):
			add(name, first(args), "give the full path of %s", first(args)) // OpenVPN looks in its own folder
		default:
			files := args
			if name == "plugin" { // its own arguments, e.g. a settings file, may be one string
				more, _ := words(strings.Join(args[1:], " "))
				files = append([]string{args[0]}, more...)
			}
			named := name != "engine" && name != "providers"
			for i, a := range files {
				if i == 0 && named || strings.HasPrefix(a, "/") {
					exists(name, a)
				}
			}
		}
	})
	if script != "" && level < 2 {
		add(script, "", "OpenVPN runs no script without a \"script-security 2\" line")
	}
	if custom && chroot {
		add("chroot", "", "own scripts and plugins cannot be checked inside it")
	}
	return out
}

// account is the user OpenVPN runs scripts as; root when nothing is set.
type account struct {
	name     string
	uid, gid uint32
}

// runsAs reads the user and group lines; an unknown name is taken as nobody.
func runsAs(raw string) account {
	id := func(s string, err error) uint32 {
		n, perr := strconv.ParseUint(s, 10, 32)
		if err != nil || perr != nil {
			return 65534
		}
		return uint32(n)
	}
	var a account
	Directives(raw, func(name string, args []string) {
		switch name {
		case "user":
			a.name = first(args)
			if u, err := user.Lookup(a.name); err == nil {
				a.uid = id(u.Uid, nil)
			} else {
				a.uid = id("", err)
			}
		case "group":
			if g, err := user.LookupGroup(first(args)); err == nil {
				a.gid = id(g.Gid, nil)
			} else {
				a.gid = id("", err)
			}
		}
	})
	return a
}

// may checks one permission (4 read, 1 execute or enter) of a file.
func (a account) may(fi os.FileInfo, bit os.FileMode) bool {
	if a.uid == 0 {
		return bit != 1 || fi.IsDir() || fi.Mode()&0o111 != 0
	}
	shift := 0
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		if st.Uid == a.uid {
			shift = 6
		} else if st.Gid == a.gid {
			shift = 3
		}
	}
	return fi.Mode().Perm()>>shift&bit != 0
}

// cannotRun says why the account cannot run the file p ("" = it can).
func (a account) cannotRun(p string) string {
	fi, err := os.Stat(p)
	if err != nil {
		return err.Error()
	}
	if fi.Mode()&0o111 == 0 {
		return p + " is not executable (chmod 755)"
	}
	if !a.may(fi, 1) || !a.may(fi, 4) && isScript(p) {
		return fmt.Sprintf("OpenVPN runs %s as %s, who may not (chmod 755)", p, a.name)
	}
	return a.cannotEnter(p)
}

// cannotEnter names the first folder above p that the account cannot enter.
func (a account) cannotEnter(p string) string {
	for d := filepath.Dir(p); ; d = filepath.Dir(d) {
		if fi, err := os.Stat(d); err == nil && !a.may(fi, 1) {
			return fmt.Sprintf("OpenVPN opens %s as %s, who cannot enter the folder %s (chmod 755)", p, a.name, d)
		}
		if d == filepath.Dir(d) {
			return ""
		}
	}
}

// isScript: the interpreter has to read it, so it must be readable too.
func isScript(p string) bool {
	f, err := os.Open(p)
	if err != nil {
		return true
	}
	defer func() { _ = f.Close() }()
	b := make([]byte, 2)
	n, _ := f.Read(b)
	return n == 2 && string(b) == "#!"
}

// CheckCRLs says which "crl-verify" files or folders of raw OpenVPN could not
// use on this machine. It reads them again at every connection, as the user
// it changed to; without one it lets nobody in.
func CheckCRLs(raw, dir string) []string {
	var out []string
	who := runsAs(raw)
	Directives(raw, func(name string, args []string) {
		if name != "crl-verify" || len(args) == 0 {
			return
		}
		p := args[0]
		if !filepath.IsAbs(p) {
			p = filepath.Join(dir, p)
		}
		fi, err := os.Stat(p)
		folder := len(args) > 1 && args[1] == "dir"
		switch {
		case err != nil:
			out = append(out, fmt.Sprintf("crl-verify: %s is missing on this node", args[0]))
			return
		case folder != fi.IsDir():
			out = append(out, fmt.Sprintf("crl-verify: %s is not what the line says", args[0]))
			return
		case !folder:
			if _, err := ReadCRLFile(p); err != nil {
				out = append(out, fmt.Sprintf("crl-verify: %v", err))
				return
			}
		}
		if why := who.cannotOpen(p, fi, folder); why != "" {
			out = append(out, "crl-verify: "+why)
		}
	})
	return out
}

func (a account) cannotOpen(p string, fi os.FileInfo, folder bool) string {
	if !a.may(fi, 4) && !folder || folder && !a.may(fi, 1) {
		return fmt.Sprintf("OpenVPN reads %s as %s, who may not", p, a.name)
	}
	return a.cannotEnter(p)
}
