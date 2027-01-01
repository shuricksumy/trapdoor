// Nodes → Add a node: the new node's docker-compose.yml, .env and next steps,
// from the same code as the configurator on GitHub Pages
// (configurator/configure.js, layout "node") and the repository's
// docker-compose.remote.yml, which the page passes in.
import { defaults, render, newSecrets } from '../../../configurator/configure.js';

export { newSecrets };

/** The image tag that matches this web UI: its release, or latest between releases. */
export function imageTag(version) {
  const m = /^v?(\d+\.\d+\.\d+)$/.exec(version || '');
  return m ? m[1] : 'latest';
}

/** The agent port from the node's address (https://203.0.113.5:9443 → 9443). */
export function agentPort(url) {
  try {
    const p = new URL(url).port;
    return p ? Number(p) : 9443;
  } catch {
    return 9443;
  }
}

export const vpnDefaults = () => {
  const d = defaults();
  return { ovpnPort: d.ovpnPort, ovpnProto: d.ovpnProto, wg: d.wg, wgPort: d.wgPort, awg: d.awg, awgPort: d.awgPort, nat: d.nat };
};

/**
 * n: { name, machine, connect, url, joinUrl, token, webKey, version, vpn }; connect
 * 'out': the node connects to this web UI and has no url. Returns render()'s
 * { errors, files, steps }. Errors use the configurator's field names
 * (node, nodeUrl, joinUrl, ovpnPort, …).
 */
export function nodeFiles(n, remoteCompose, secrets) {
  const o = {
    ...defaults(),
    ...n.vpn,
    layout: 'node',
    connect: n.connect || 'in',
    join: true,
    tag: imageTag(n.version),
    node: (n.name || '').trim(),
    machine: (n.machine || '').trim(),
    nodeUrl: (n.url || '').trim(),
    joinUrl: (n.joinUrl || '').trim().replace(/\/+$/, ''),
    joinToken: n.token || '',
    joinFingerprint: n.webKey || '',
  };
  o.agentPort = agentPort(o.nodeUrl);
  return render(o, { 'docker-compose.remote.yml': remoteCompose }, secrets);
}
