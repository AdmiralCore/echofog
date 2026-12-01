// The Settings card that chooses the protocol the node runs on (T11.7). The default stays 1 until T15.5.
export default {
  en: {
    'protocol.title': 'Protocol version',
    'protocol.hint': 'Version 2 is the network EchoFog uses, with its own keys and data folder. The choice applies after EchoFog is restarted.',
    'protocol.v1': 'Version 1 (out of date)',
    'protocol.v2': 'Version 2',
    'protocol.running': 'Running now: version {n}',
    'protocol.now': 'Running now',
    'protocol.pending': 'After restart: version {n}',
    'protocol.warn1': 'Version 1 is out of date: contacts on version 2 cannot see it. Contacts and chats are not moved between the versions.',
    'protocol.oldNote': 'Protocol 1 is out of date: contacts on protocol 2 cannot see this profile. The protocol is changed in Settings and applies after a restart.',
    'protocol.saved': 'Saved. Restart EchoFog to switch.',
  },
  ru: {
    'protocol.title': 'Версия протокола',
    'protocol.hint': 'Версия 2 — основная сеть EchoFog со своими ключами и своей папкой данных. Выбор применяется после перезапуска EchoFog.',
    'protocol.v1': 'Версия 1 (устарела)',
    'protocol.v2': 'Версия 2',
    'protocol.running': 'Сейчас работает версия {n}',
    'protocol.now': 'Работает сейчас',
    'protocol.pending': 'После перезапуска: версия {n}',
    'protocol.warn1': 'Версия 1 устарела: контакты версии 2 её не видят. Контакты и чаты между версиями не переносятся.',
    'protocol.oldNote': 'Протокол 1 устарел: контакты протокола 2 этот профиль не видят. Протокол меняется в настройках и применяется после перезапуска.',
    'protocol.saved': 'Сохранено. Для переключения перезапустите EchoFog.',
  },
};
