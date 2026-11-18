// The stage of a voice room's call, as the screen reads it (STAGE-UI-1, docs/protocol/v2/stage.md). Stubs: the behaviour comes next.
export const MAX_LISTENER_FACES = 0;
export function stageOn() { return false; }
export function splitRoom(members) { return { speakers: members, listeners: [] }; }
export function deviceIn() { return ''; }
export function handQueue() { return []; }
export function withoutList() { return []; }
export function myStanding() { return 'open'; }
export function youKey() { return ''; }
