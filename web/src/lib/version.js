// The running version, its release notes, and the notice about a newer one.

export const repoURL = 'https://github.com/shuricksumy/trapdoor';

/** Short form for builds between releases: v0.4.1-3-gabc1234 → v0.4.1+. */
export const shortVersion = (v) => (/^v?\d+\.\d+\.\d+-/.test(v) ? v.replace(/-.*/, '') + '+' : v);

/** Release notes for a release (1.2.3 or v1.2.3), the project page otherwise. */
export const versionURL = (v) => (/^v?\d+\.\d+\.\d+$/.test(v) ? `${repoURL}/releases/tag/v${v.replace(/^v/, '')}` : repoURL);

/** "Trapdoor 0.18.0 is out; this is 0.17.1." */
export function updateText(update, current) {
  const mine = /^v?\d+\.\d+\.\d+/.test(current) ? `this is ${shortVersion(current).replace(/^v/, '')}` : 'this build is older';
  return `Trapdoor ${update.version} is out; ${mine}.`;
}

/** Whether to show the notice: hidden = the release hidden in this browser. */
export const showUpdate = (update, hidden, admin) => !!update && admin && update.version !== hidden;
