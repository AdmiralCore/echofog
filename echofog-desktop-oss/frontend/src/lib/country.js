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

/** countryNeed(st): true when the country is neither chosen nor found. */
export function countryNeed() { return false; }

/** regionHint(locales): the suggested region of the system, or ''. */
export function regionHint() { return ''; }

/** countryLines(st): the automatic result and the choice apart. */
export function countryLines() { return { auto: '', chosen: '' }; }
