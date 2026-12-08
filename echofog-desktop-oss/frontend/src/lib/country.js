// The country the app assumes for its network route (protocol 2). The core takes it from the user's
// setting first, else from what peers see of the public address; on a computer behind one entry node
// the second source often stays silent, and then the route is the strictest one and direct
// connections are off. These helpers say when the app has to ask, and what it may suggest.

// ISO 3166-1 alpha-2. The visible names come from Intl.DisplayNames, so they follow the UI language
// without a second translation table.
export const COUNTRY_CODES = (
  'AD AE AF AG AI AL AM AO AQ AR AS AT AU AW AX AZ BA BB BD BE BF BG BH BI BJ BL BM BN BO BQ BR BS BT BV BW BY BZ ' +
  'CA CC CD CF CG CH CI CK CL CM CN CO CR CU CV CW CX CY CZ DE DJ DK DM DO DZ EC EE EG EH ER ES ET FI FJ FK FM FO FR ' +
  'GA GB GD GE GF GG GH GI GL GM GN GP GQ GR GS GT GU GW GY HK HM HN HR HT HU ID IE IL IM IN IO IQ IR IS IT JE JM JO JP ' +
  'KE KG KH KI KM KN KP KR KW KY KZ LA LB LC LI LK LR LS LT LU LV LY MA MC MD ME MF MG MH MK ML MM MN MO MP MQ MR MS MT ' +
  'MU MV MW MX MY MZ NA NC NE NF NG NI NL NO NP NR NU NZ OM PA PE PF PG PH PK PL PM PN PR PS PT PW PY QA RE RO RS RU RW ' +
  'SA SB SC SD SE SG SH SI SJ SK SL SM SN SO SR SS ST SV SX SY SZ TC TD TF TG TH TJ TK TL TM TN TO TR TT TV TW TZ UA UG ' +
  'UM US UY UZ VA VC VE VG VI VN VU WF WS YE YT ZA ZM ZW'
).split(' ');

/** countryNeed(st): true when the country is neither chosen nor found: st is the answer of GetCountry
 *  ({ protocol, code, source, detected, auto }). Only protocol 2 has the setting. */
export function countryNeed(st) {
  return !!st && st.protocol === 2 && !st.code && (st.source === 'unknown' || !st.detected);
}

/** regionHint(locales): the region of the first language tag that has one ("uk-UA" gives "UA"), or
 *  '' when none does or the region is not on the list. It is only a suggestion for the question: the
 *  language and the time zone of the system are no source of the country, the person confirms it. */
export function regionHint(locales) {
  for (const l of locales || []) {
    const m = /^[A-Za-z]{2,3}(?:-[A-Za-z]{4})?-([A-Za-z]{2})(?:$|-)/.exec(String(l || ''));
    const cc = m ? m[1].toUpperCase() : '';
    if (cc && COUNTRY_CODES.includes(cc)) return cc;
  }
  return '';
}

/** askPreselect(st, locales): what the question "Which country are you in?" starts with: the country the
 *  node suggests from the address peers see (st.suggested), else the region of the system language.
 *  from says which of the two it is ('core', 'system', or '' when neither names a country on the list).
 *  It is only a start: the person confirms it, and the choice is saved as their own. */
export function askPreselect(st, locales) {
  const cc = String((st && st.suggested) || '').toUpperCase();
  if (cc && COUNTRY_CODES.includes(cc)) return { value: cc, from: 'core' };
  const sys = regionHint(locales);
  return sys ? { value: sys, from: 'system' } : { value: '', from: '' };
}

/** createAsk(locales): the state of the question. update(st) gives { value, from } for the status the node
 *  answered last, until the person picks a country: pick(cc) keeps it, and a later status (the shell asks
 *  again every 30 s) does not take it back. */
export function createAsk(locales) {
  let picked = '';
  return {
    update(st) {
      return picked ? { value: picked, from: '' } : askPreselect(st, locales);
    },
    pick(cc) {
      picked = cc || '';
      return { value: picked, from: '' };
    },
  };
}

/** countryLines(st): what the country card says, the automatic result and the person's choice apart:
 *  { auto: 'UA' | '' (not determined), chosen: 'UA' | 'none' | '' }. */
export function countryLines(st) {
  if (!st) return { auto: '', chosen: '' };
  const auto = st.auto || (st.source === 'auto' ? st.detected || '' : '');
  return { auto, chosen: st.code || '' };
}
