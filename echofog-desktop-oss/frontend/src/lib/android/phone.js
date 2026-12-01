// The short screen of the phone: contacts and messages (views/PhoneHome.svelte). It stands in until
// the desktop's chats work on Android (E19-2) and goes then. It calls only the Phone methods of the
// bridge's allow list.

// How often a contact link that is shown is read again. It changes with the entry node and expires;
// reading the standing one costs the core nothing new, but it waits while there is no way in.
const LINK_AGE_MS = 30_000;

/**
 * The state of the screen. onChange gets a new copy after every change:
 * { self, link, linkError, contacts, open, messages, draft, sending, refreshError }. open is the
 * node of the chat shown, or ''; draft is what is typed for that chat.
 */
export function createPhone(App, onChange = () => {}, { now = Date.now } = {}) {
  const state = {
    self: '', link: '', linkError: '', contacts: [], open: '', messages: [],
    draft: '', sending: false, refreshError: '',
  };
  const drafts = new Map(); // node -> what is typed for its chat
  const tell = () => onChange({ ...state, draft: drafts.get(state.open) || '' });
  const text = (err) => String(err?.message || err);
  let running = null;
  let linkReadAt = 0;

  // the messages of the chat that is open when the answer comes, and of no other
  async function messages() {
    const node = state.open;
    if (!node) return;
    const list = (await App.PhoneHistory(node)) || [];
    if (state.open !== node) return;
    state.messages = list;
    tell();
  }

  // while there is no link it is asked at every refresh; a failure takes the old one off the screen
  async function contactLink() {
    if (state.link && now() - linkReadAt < LINK_AGE_MS) return;
    try {
      state.link = await App.PhoneContactLink();
      state.linkError = '';
      linkReadAt = now();
    } catch (err) {
      state.link = '';
      state.linkError = text(err);
    }
    tell();
  }

  async function load() {
    if (!state.self) state.self = await App.PhoneSelf();
    state.contacts = (await App.PhoneContacts()) || [];
    tell();
    await messages();
    await contactLink(); // last: it may take long, and nothing else waits for it
  }

  /**
   * Reads everything again; a refresh that is still running is the answer of the next one too. A
   * failure is shown until a refresh works.
   */
  function refresh() {
    running ||= load()
      .then(() => { state.refreshError = ''; }, (err) => { state.refreshError = text(err); })
      .then(() => { running = null; tell(); });
    return running;
  }

  async function openChat(node) {
    state.open = node;
    state.messages = [];
    tell();
    await messages();
  }

  function closeChat() {
    state.open = '';
    state.messages = [];
    tell();
  }

  async function add(link) {
    const contact = await App.PhoneAddContact(link.trim());
    state.contacts = (await App.PhoneContacts()) || [];
    await openChat(contact.node);
  }

  /** Takes what is typed for the open chat. */
  function type(value) {
    if (!state.open) return;
    drafts.set(state.open, value);
    tell();
  }

  /** Sends the open chat's draft; one send at a time. A draft is cleared only once it has gone. */
  async function send() {
    const node = state.open;
    const message = drafts.get(node) || '';
    if (!node || !message.trim() || state.sending) return;
    state.sending = true;
    tell();
    try {
      await App.PhoneSend(node, message);
      if (drafts.get(node) === message) drafts.delete(node);
    } finally {
      state.sending = false;
      tell();
    }
    await messages();
  }

  return { refresh, openChat, closeChat, add, type, send };
}
