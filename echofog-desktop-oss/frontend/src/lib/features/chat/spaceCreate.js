// Stubs for the red run of SPACE-CREATE-1: the signatures the tests and the view rely on, with no
// behaviour yet.

export const DEFAULT_TEMPLATE = 'community';

export const canCreate = () => false;

export const inviteRoleFor = () => '';

export const spaceChannelSpecs = () => [];

export function rememberInviteRole() {}

export const defaultInviteRole = () => '';

export async function createSpace() {
  throw new Error('not implemented');
}
