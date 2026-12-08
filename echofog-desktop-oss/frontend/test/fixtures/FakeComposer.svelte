<script>
  // Stands for the field of a message: the test writes into it, reads what it is given and sends.
  import { createEventDispatcher } from 'svelte/internal';
  export let text = '';
  export let replyTo = null;
  export let editing = null;
  const dispatch = createEventDispatcher();
  export function resetTone() {}
  export function forgetSent() {}
  export function focus() {}
  globalThis.__field = {
    type: (v) => { text = v; },
    text: () => text,
    reply: () => replyTo,
    submit: () => dispatch('submit', { text, metadata: '' }),
    cancel: () => dispatch('cancel'),
    editing: () => editing,
  };
</script>
<textarea></textarea>
