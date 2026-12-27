// The steps to run a client as a service on a Linux machine, with the unit
// its VPN ships: openvpn-client@<name>, wg-quick@<name> or awg-quick@<name>. Names are safe in a
// shell: the server allows only letters, digits and _.@- in them.

/** Whether profiles from this client template ask for a username and password. */
export function asksLogin(raw) {
  let block = '';
  for (const l of (raw || '').split('\n').map((x) => x.trim())) {
    if (block) {
      if (l === `</${block}>`) block = '';
    } else if (/^<[^/].*>$/.test(l)) block = l.slice(1, -1);
    else if (/^auth-user-pass(\s|$)/.test(l)) return true;
  }
  return false;
}

/**
 * Why the machine could not log in by itself: 'code' (the authenticator's
 * code changes), 'password' (none is set, and OpenVPN asks when the file has
 * none), or '' when it can. auth: GET …/auth.
 */
export function loginProblem(asks, auth) {
  if (!asks) return '';
  if (auth?.totp) return 'code';
  return auth?.static_password ? '' : 'password';
}

/** The commands for client `name`; login: its profile asks for one. */
export function linuxSteps(name, login) {
  const dir = '/etc/openvpn/client';
  const unit = `openvpn-client@${name}`;
  return {
    packages: 'sudo apt install openvpn',
    copy: `scp ${name}.conf USER@MACHINE:`,
    // bash asks for it, so the password is not in the shell's history
    password: login ? `sudo bash -c 'umask 077; IFS= read -rsp "VPN password: " p; printf "%s\\n%s\\n" "${name}" "$p" > ${dir}/${name}.pass; echo'` : '',
    install: `sudo install -m 600 ${name}.conf ${dir}/${name}.conf && sudo systemctl enable ${unit} && sudo systemctl restart ${unit}`,
    status: `systemctl status ${unit}`,
    log: `sudo journalctl -u ${unit} -n 30`,
    // kill, not stop: stop waits a minute and a half for a service that is asking
    unstick: login ? `sudo systemctl kill -s KILL ${unit}; sudo rm -f /run/systemd/ask-password/ask.*` : '',
    remove: `sudo systemctl disable --now ${unit}; sudo rm -f ${dir}/${name}.conf${login ? ` ${dir}/${name}.pass` : ''}`,
  };
}

/** The network interface of a client, which wg-quick names after the file: at most 15 characters, no @. */
export const ifaceName = (name) => name.replaceAll('@', '-').slice(0, 15);

/** The commands for a WireGuard or AmneziaWG (awg) client; dns: its config has a DNS line. */
export function wgLinuxSteps(name, { awg = false, dns = false } = {}) {
  const dir = awg ? '/etc/amnezia/amneziawg' : '/etc/wireguard';
  const iface = ifaceName(name);
  const file = `${dir}/${iface}.conf`;
  const unit = `${awg ? 'awg' : 'wg'}-quick@${iface}`;
  return {
    iface,
    file,
    packages: awg
      ? 'sudo apt install software-properties-common python3-launchpadlib gnupg2 linux-headers-$(uname -r) && sudo add-apt-repository ppa:amnezia/ppa && sudo apt install amneziawg'
      : 'sudo apt install --no-install-recommends wireguard-tools iptables', // what it recommends can bring another kernel
    // only where nothing has it: openresolv would replace systemd-resolved
    dns: dns ? `sudo sh -c 'command -v resolvconf || apt install openresolv'` : '',
    copy: `scp ${name}.conf USER@MACHINE:`,
    install: `sudo install -D -m 600 ${name}.conf ${file} && sudo systemctl enable ${unit} && sudo systemctl restart ${unit}`,
    status: `sudo ${awg ? 'awg' : 'wg'} show ${iface}`,
    log: `sudo journalctl -u ${unit} -n 30`,
    remove: `sudo systemctl disable --now ${unit}; sudo rm -f ${file}`,
  };
}
