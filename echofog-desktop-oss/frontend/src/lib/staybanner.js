/**
 * The banner of the chat list on a phone: without staying connected the app gets nothing in the
 * background. `connected` is what the host says (true / false), or null until it has answered.
 */
export const showStayBanner = ({ phone, connected }) => !!phone && connected === false;
