// Scripts for clients going online and offline: what the editor explains,
// the examples, and a script's state in words.

/**
 * The variables of a script: [name, what it is, example, when: '' (always) | 'offline' | 'test'].
 * A test compares them with the ones the web process sets (internal/web/clientscripts.go).
 */
export const variables = [
  ['TD_EVENT', 'What happened: online or offline', 'online', ''],
  ['TD_CLIENT', "The client's name", 'my-phone', ''],
  ['TD_DISPLAY_NAME', 'Its display name; the client name when it has none', 'My phone', ''],
  ['TD_OWNER', 'The person or place it belongs to (People & places)', 'Anna', ''],
  ['TD_DEVICE', 'The device it is on', 'Phone', ''],
  ['TD_CLIENT_EMAIL', "The client's email address", 'anna@example.com', ''],
  ['TD_SERVER_NAME', 'The VPN server', 'OpenVPN', ''],
  ['TD_SERVER_ID', "The server's id", 'openvpn', ''],
  ['TD_SERVER_TYPE', 'openvpn, wireguard or amneziawg', 'openvpn', ''],
  ['TD_VPN_ADDRESS', "The client's address in the VPN", '10.8.0.10', ''],
  ['TD_REAL_ADDRESS', 'The internet address it connects from', '203.0.113.5', ''],
  ['TD_CONNECTED_AT', 'When it came online (UTC)', '2027-01-15T08:00:00Z', ''],
  ['TD_SESSION', 'The same text for online and the offline that follows, e.g. to close a ticket', 'openvpn-my-phone-1799999999', ''],
  ['TD_DISCONNECTED_AT', 'When it went offline (UTC)', '2027-01-15T09:30:00Z', 'offline'],
  ['TD_DURATION_SECONDS', 'How long it was online', '5400', 'offline'],
  ['TD_BYTES_UPLOADED', 'Bytes the client sent', '1048576', 'offline'],
  ['TD_BYTES_DOWNLOADED', 'Bytes the client received', '5242880', 'offline'],
  ['TD_TEST', '1 when you pressed Test, else empty', '1', 'test'],
];

/** Code to start from. */
export const examples = [
  {
    id: 'condition',
    title: 'Only for one client',
    text: 'The basic pattern: a condition on who and what',
    name: 'my-phone.sh',
    code: `#!/bin/bash
# Runs when a client goes online or offline.

if [ "$TD_CLIENT" = "my-phone" ] && [ "$TD_EVENT" = "online" ]; then
  echo "$TD_DISPLAY_NAME is here, address $TD_VPN_ADDRESS"
fi

if [ "$TD_CLIENT" = "my-phone" ] && [ "$TD_EVENT" = "offline" ]; then
  echo "$TD_DISPLAY_NAME left after $TD_DURATION_SECONDS seconds"
fi
`,
  },
  {
    id: 'home',
    title: 'Home automation',
    text: 'Calls a webhook, e.g. of Home Assistant',
    name: 'home-automation.sh',
    code: `#!/bin/bash
# Home Assistant: make an automation with a webhook trigger, and use its
# address here. In the automation: trigger.data.client, trigger.data.event
url="http://192.168.1.10:8123/api/webhook/vpn-client"

curl -fsS -m 10 "$url" \\
  --data-urlencode "event=$TD_EVENT" \\
  --data-urlencode "client=$TD_CLIENT" \\
  --data-urlencode "person=$TD_OWNER"
echo "sent: $TD_CLIENT is $TD_EVENT"
`,
  },
  {
    id: 'push',
    title: 'Push message',
    text: 'A message on your phone through ntfy',
    name: 'push.sh',
    code: `#!/bin/bash
# ntfy: use your own server, or a topic name nobody can guess.
topic="https://ntfy.example.com/my-vpn"

case "$TD_EVENT" in
  online)  text="$TD_DISPLAY_NAME is online from $TD_REAL_ADDRESS" ;;
  offline) text="$TD_DISPLAY_NAME is offline after $((TD_DURATION_SECONDS / 60)) min" ;;
  *)       text="Test from trapdoor" ;;
esac

curl -fsS -m 10 -d "$text" "$topic" >/dev/null && echo "sent: $text"
`,
  },
  {
    id: 'show',
    title: 'Show all variables',
    text: 'Prints what a script gets; good for a first test',
    name: 'show-variables.sh',
    code: `#!/bin/bash
# Press Test: the output lists every variable and its value.
env | grep '^TD_' | sort
`,
  },
];

const keywords = 'if|then|else|elif|fi|case|esac|for|while|until|do|done|in|function|select|return|exit|break|continue|local|export|readonly|set|unset|shift|source|echo|printf|test|true|false';
const varRe = String.raw`\$\{[^}\n]*\}|\$[A-Za-z_]\w*|\$[\d@*#?$!]`;
const tokens = new RegExp(
  [
    String.raw`(?<comment>(?<=^|[\s;(])#[^\n]*)`,
    String.raw`(?<string>'[^']*'?|"(?:\\[\s\S]|[^"\\])*"?)`,
    `(?<var>${varRe})`,
    String.raw`(?<word>(?<![\w./$-])(?:${keywords})(?![\w./=-]))`,
  ].join('|'),
  'gm',
);

/** Shell code in coloured pieces: [{ text, kind: '' | 'comment' | 'string' | 'var' | 'word' }]; together they are the code. */
export function highlight(code) {
  const out = [];
  const add = (text, kind) => text && out.push({ text, kind });
  let at = 0;
  for (const m of code.matchAll(tokens)) {
    add(code.slice(at, m.index), '');
    at = m.index + m[0].length;
    const kind = Object.keys(m.groups).find((k) => m.groups[k] !== undefined);
    if (kind === 'string' && m[0][0] === '"') {
      let i = 0;
      for (const v of m[0].matchAll(new RegExp(varRe, 'g'))) {
        add(m[0].slice(i, v.index), 'string');
        add(v[0], 'var');
        i = v.index + v[0].length;
      }
      add(m[0].slice(i), 'string');
    } else add(m[0], kind);
  }
  add(code.slice(at), '');
  return out;
}

/** The line a shell error is about, or 0. */
export const errorLine = (message) => Number(/line (\d+)/.exec(message ?? '')?.[1] ?? 0);

/** Put text in place of the selection: { value, at: where the cursor goes }. */
export const insertAt = (value, start, end, text) => ({ value: value.slice(0, start) + text + value.slice(end), at: start + text.length });

/** What is wrong with a new script's name, or ''. */
export function nameProblem(name, taken = []) {
  if (!/^[A-Za-z0-9][A-Za-z0-9._-]{0,60}\.sh$/.test(name)) return 'Letters, digits, dots, dashes and underscores, ending in .sh';
  return taken.includes(name) ? 'This node has a script with this name' : '';
}

/** A free name like the wanted one. */
export function freeName(name, taken = []) {
  const base = name.replace(/\.sh$/, '');
  let out = name;
  for (let i = 2; taken.includes(out); i++) out = `${base}-${i}.sh`;
  return out;
}

export const emptyRule = () => ({ on: false, online: true, offline: true, servers: [], clients: [] });

/** A stored rule; one that was never set starts with both events. */
export const ruleOf = (r) => (r && (r.on || r.online || r.offline) ? r : { ...emptyRule(), servers: r?.servers ?? [], clients: r?.clients ?? [] });

const count = (n, one, many = one + 's') => `${n} ${n === 1 ? one : many}`;

/** For whom a script runs, in words. nameOf: server id → name; labelOf: "server/client" → name. */
export function scopeText(rule, nameOf = (x) => x, labelOf = (k) => k.slice(k.indexOf('/') + 1)) {
  const parts = [];
  if (rule.servers.length) parts.push(rule.servers.length > 2 ? `all clients of ${count(rule.servers.length, 'server')}` : `all clients of ${rule.servers.map(nameOf).join(' and ')}`);
  if (rule.clients.length) parts.push(rule.clients.length > 2 ? count(rule.clients.length, 'client') : rule.clients.map(labelOf).join(' and '));
  return parts.length ? parts.join(', and ') : 'every client of every server';
}

/** A script's state: [pill, word, why]. */
export function scriptState(s) {
  if (s.missing) return ['bad', 'File is gone', 'It is switched on, but its file is not in the folder any more.'];
  if (s.problem) return ['bad', 'Cannot run', s.problem];
  if (!s.rule.on) return ['off', 'Off', ''];
  const last = s.runs.find((r) => r.event !== 'test');
  if (last && !last.ok) return ['bad', 'Last run failed', [last.error, (last.output ?? '').trim().split('\n').at(-1)].filter(Boolean).join(': ')];
  return ['ok', 'On', ''];
}

/** The path of the API for a node's script; '-' is the web UI's own node. */
export const scriptPath = (node, name) => `/client-scripts/${encodeURIComponent(node || '-')}/${encodeURIComponent(name)}`;
/** The page of a script. */
export const scriptPage = (node, name) => `/scripts?node=${encodeURIComponent(node || '-')}&name=${encodeURIComponent(name)}`;
