// The calls another device of the account answered or refused (MULTIDEVICE-3-SYNC): they ring here no more, also when
// the word arrives while the ring is still being put up.
export function answeredElsewhere(max = 64) {
  const ids = [];
  return {
    has: (id) => ids.includes(id),
    add: (id) => {
      ids.push(id);
      if (ids.length > max) ids.shift();
    },
  };
}
