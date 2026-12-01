// The short screen of the phone: contacts and messages (views/PhoneHome.svelte). It stands in until
// the desktop's chats work on Android (E19-2) and goes then. It calls only the Phone methods of the
// bridge's allow list.

/**
 * The state of the screen. onChange gets a new copy after every change:
 * { self, link, linkError, contacts, open, messages }. open is the node of the chat shown, or ''.
 */
export function createPhone(App, onChange = () => {}) {
  const state = { self: '', link: '', linkError: '', contacts: [], open: '', messages: [] };
  const tell = () => onChange({ ...state });
  const text = (err) => String(err?.message || err);
  let running = null;

  // the messages of the chat that is open when the answer comes, and of no other
  async function messages() {
    const node = state.open;
    if (!node) return;
    const list = (await App.PhoneHistory(node)) || [];
    if (state.open !== node) return;
    state.messages = list;
    tell();
  }

  async function load() {
    if (!state.self) state.self = await App.PhoneSelf();
    if (!state.link) {
      try {
        state.link = await App.PhoneContactLink();
        state.linkError = '';
      } catch (err) {
        state.linkError = text(err);
      }
    }
    state.contacts = (await App.PhoneContacts()) || [];
    tell();
    await messages();
  }

  /** Reads everything again; a refresh that is still running is the answer of the next one too. */
  function refresh() {
    running ||= load().finally(() => { running = null; });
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

  async function send(message) {
    const node = state.open;
    await App.PhoneSend(node, message);
    await messages();
  }

  return { refresh, openChat, closeChat, add, send };
}
