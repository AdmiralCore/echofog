// Colour helpers of the appearance panel and of the own accent: hex <-> rgb <-> hsl.
// ink([r,g,b]) - the ink over a fill of this colour: '#000' or '#fff', whichever has the larger contrast with the fill.
/* eslint-disable */
export const hex2rgb=h=>{h=h.replace('#','');if(h.length===3)h=[...h].map(c=>c+c).join('');const n=parseInt(h,16);return [n>>16,n>>8&255,n&255]};
export const rgb2hex=a=>'#'+a.map(v=>Math.round(v).toString(16).padStart(2,'0')).join('');
export function rgb2hsl([r,g,b]){r/=255;g/=255;b/=255;const mx=Math.max(r,g,b),mn=Math.min(r,g,b),l=(mx+mn)/2,d=mx-mn;let h=0,s=0;
 if(d){s=d/(1-Math.abs(2*l-1));h=mx===r?((g-b)/d)%6:mx===g?(b-r)/d+2:(r-g)/d+4;h*=60;if(h<0)h+=360}
 return [Math.round(h),Math.round(s*100),Math.round(l*100)]}
export function hsl2rgb([h,s,l]){s/=100;l/=100;const k=n=>(n+h/30)%12,a=s*Math.min(l,1-l),f=n=>l-a*Math.max(-1,Math.min(k(n)-3,9-k(n),1));return [f(0),f(8),f(4)].map(v=>Math.round(v*255))}
const lin=v=>{v/=255;return v<=0.03928?v/12.92:((v+0.055)/1.055)**2.4};
// the ink is the one of black and white that has the larger contrast with the fill: at least 4.58 to 1 for any colour (public/theme-boot.js keeps a copy)
export const ink=([r,g,b])=>{const L=0.2126*lin(r)+0.7152*lin(g)+0.0722*lin(b);return L>0.1791?'#000':'#fff'};
