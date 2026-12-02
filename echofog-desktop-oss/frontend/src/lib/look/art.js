/* eslint-disable */
// The drawn layers of the landscape themes (LOOK-10): hills, ridges, pines, clouds, grass, stars, snow and the aurora ridge are
// made in code as SVG and handed to CSS as custom properties (--s-*) on <html> (stores/scene.js). Nothing is downloaded: no pictures,
// no network. The generators are the ones of the D13 sample (05-scene-art.js), unchanged; the seeds make every run the same.
// Only the layers of the chosen theme are made.
function rng(s){return()=>(s=(Math.imul(s,1664525)+1013904223)>>>0)/4294967296}
const f1=v=>(+v).toFixed(1), L=(a,b,t)=>a+(b-a)*t;
const uri=(w,h,b,crisp)=>`url("data:image/svg+xml,${encodeURIComponent(`<svg xmlns='http://www.w3.org/2000/svg' width='${w}' height='${h}' viewBox='0 0 ${w} ${h}' preserveAspectRatio='none'${crisp?" shape-rendering='crispEdges'":''}>${b}</svg>`)}")`;
/* острый хребет, по желанию со снежными шапками; левый и правый край совпадают, плитка бесшовная */
function ridge(w,h,n,top,amp,col,seed,snow){const r=rng(seed),y=[];for(let i=0;i<n;i++)y.push(top+r()*amp);y.push(y[0]);
 let d=`M0 ${f1(y[0])}`,caps='';for(let i=1;i<=n;i++)d+=`L${f1(i*w/n)} ${f1(y[i])}`;
 if(snow)for(let i=1;i<n;i++)if(y[i]<y[i-1]&&y[i]<y[i+1]&&y[i]<top+amp*.5){const x=i*w/n,t=y[i],xl=L(x,(i-1)*w/n,.34),yl=L(t,y[i-1],.34),xr=L(x,(i+1)*w/n,.34),yr=L(t,y[i+1],.34),k=(xr-xl)*.07;
  caps+=`<path d='M${f1(x)} ${f1(t)}L${f1(xl)} ${f1(yl)}L${f1(L(xl,xr,.28))} ${f1(L(yl,yr,.28)-k)}L${f1(L(xl,xr,.5))} ${f1(L(yl,yr,.5)+k)}L${f1(L(xl,xr,.74))} ${f1(L(yl,yr,.74)-k)}L${f1(xr)} ${f1(yr)}Z' fill='${snow}'/>`}
 return uri(w,h,`<path d='${d}V${h}H0Z' fill='${col}'/>${caps}`)}
/* плавные холмы */
function hills(w,h,n,top,amp,col,seed){const r=rng(seed),y=[];for(let i=0;i<n;i++)y.push(top+r()*amp);const m=i=>(y[(i+n-1)%n]+y[i%n])/2;
 let d=`M0 ${f1(m(0))}`;for(let i=0;i<n;i++)d+=`Q${f1((i+.5)*w/n)} ${f1(y[i])} ${f1((i+1)*w/n)} ${f1(m(i+1))}`;return uri(w,h,`<path d='${d}V${h}H0Z' fill='${col}'/>`)}
/* ряд ёлок в четыре яруса, по желанию в снегу */
function pines(w,h,n,col,seed,snow,minH){const r=rng(seed);let b=`<rect y='${f1(h*.95)}' width='${w}' height='${f1(h*.05)}' fill='${col}'/>`;
 for(let i=0;i<n;i++){const hh=h*(minH+r()*(1-minH)),ww=hh*.2,x=Math.min(w-ww,Math.max(ww,(i+.2+r()*.6)*w/n)),top=h-hh;
  for(let t=0;t<4;t++){const y0=top+t*hh*.19,dy=hh*.36,k=ww*(.42+t*.2);b+=`<path d='M${f1(x)} ${f1(y0)}L${f1(x-k)} ${f1(y0+dy)}L${f1(x+k)} ${f1(y0+dy)}Z' fill='${col}'/>`;
   if(snow)b+=`<path d='M${f1(x)} ${f1(y0)}L${f1(x-k*.55)} ${f1(y0+dy*.55)}L${f1(x-k*.15)} ${f1(y0+dy*.42)}L${f1(x+k*.2)} ${f1(y0+dy*.6)}L${f1(x+k*.55)} ${f1(y0+dy*.55)}Z' fill='${snow}'/>`}
  b+=`<rect x='${f1(x-ww*.08)}' y='${f1(top+hh*.9)}' width='${f1(ww*.16)}' height='${f1(hh*.1)}' fill='${col}'/>`}
 return uri(w,h,b)}
function clouds(w,h,n,col,seed){const r=rng(seed);let b='';for(let i=0;i<n;i++){const cx=(i+.5)*w/n+(r()-.5)*w/n*.2,cy=h*(.34+r()*.4),s=h*(.11+r()*.09);
  for(let j=0;j<5;j++)b+=`<ellipse cx='${f1(cx+(j-2)*s*.8)}' cy='${f1(cy+(j%2?-s*.3:s*.05))}' rx='${f1(s*(1+.3*r()))}' ry='${f1(s*(.62+.2*r()))}' fill='${col}'/>`;
  b+=`<rect x='${f1(cx-s*2.2)}' y='${f1(cy)}' width='${f1(s*4.4)}' height='${f1(s*.7)}' rx='${f1(s*.35)}' fill='${col}'/>`}return uri(w,h,b)}
function grass(w,h,seed){const r=rng(seed),g=['#2f8f3f','#3fa34d','#57b85a','#2a7a38'];let b='';
 for(let i=0;i<46;i++){const x=14+r()*(w-28),hh=h*(.35+r()*.6),bend=(r()-.5)*24,c=g[r()*4|0];
  b+=`<path d='M${f1(x)} ${h}Q${f1(x+bend*.2)} ${f1(h-hh*.6)} ${f1(x+bend)} ${f1(h-hh)}' stroke='${c}' stroke-width='${f1(1.6+r()*1.6)}' fill='none' stroke-linecap='round'/>`;
  if(r()<.24){const fc=['#ff5147','#ffd23f','#ffffff','#ff8fb3'][r()*4|0];b+=`<circle cx='${f1(x+bend)}' cy='${f1(h-hh)}' r='${f1(3+r()*2.5)}' fill='${fc}'/><circle cx='${f1(x+bend)}' cy='${f1(h-hh)}' r='1.3' fill='#5a3a10'/>`}}
 return uri(w,h,b)}
function city(w,h,n,col,seed){const r=rng(seed);let b='';for(let i=0;i<n;i++){const bw=w/n*(.5+r()*.45),x=i*w/n+r()*(w/n-bw),bh=h*(.25+r()*.7),y=h-bh,k=3+(r()*3|0);
  let d=`M${f1(x)} ${h}V${f1(y+r()*bh*.25)}`;for(let j=1;j<=k;j++)d+=`L${f1(x+bw*j/k)} ${f1(y+r()*bh*.28)}`;b+=`<path d='${d}V${h}Z' fill='${col}'/>`;
  if(r()<.3)b+=`<rect x='${f1(x+bw*.4)}' y='${f1(y-bh*.25)}' width='2' height='${f1(bh*.3)}' fill='${col}'/>`}return uri(w,h,b)}
function stars(w,h,n,seed){const r=rng(seed);let b='';for(let i=0;i<n;i++)b+=`<circle cx='${f1(r()*w)}' cy='${f1(r()*h)}' r='${f1(.5+r()*1.1)}' fill='#fff' opacity='${f1(.3+r()*.7)}'/>`;return uri(w,h,b)}
/* пиксельные текстуры и рельеф для «Блоков» */
function tex(n,cols,seed){const r=rng(seed);let b='';for(let y=0;y<n;y++)for(let x=0;x<n;x++)b+=`<rect x='${x}' y='${y}' width='1' height='1' fill='${cols[r()*cols.length|0]}'/>`;return uri(n,n,b,1)}
function grassTop(seed){const r=rng(seed),g=['#5fae3a','#52992f','#6cc044'];let b='';for(let x=0;x<16;x++){const d=3+(r()*3|0);for(let y=0;y<d;y++)b+=`<rect x='${x}' y='${y}' width='1' height='1' fill='${g[r()*3|0]}'/>`}return uri(16,16,b,1)}
function pclouds(w,h,n,seed){const r=rng(seed),u=8;let b='';for(let i=0;i<n;i++){const x=Math.round(((i+.15+r()*.3)*w/n)/u)*u,y=Math.round(h*(.2+r()*.45)/u)*u,n2=6+(r()*5|0);
  b+=`<rect x='${x}' y='${y}' width='${n2*u}' height='${u*2}' fill='#fff'/><rect x='${x+u*2}' y='${y-u}' width='${(n2-3)*u}' height='${u}' fill='#fff'/><rect x='${x+u}' y='${y+u*2}' width='${(n2-2)*u}' height='${u}' fill='#dfe9f6'/>`}return uri(w,h,b,1)}
function terrain(w,h,n,seed){const r=rng(seed),u=w/n,hs=[];let lv=2,b='';for(let i=0;i<n;i++){lv=Math.max(1,Math.min(4,lv+((r()*3|0)-1)));hs.push(lv)}hs[n-1]=hs[0];
 hs.forEach((l,i)=>{const y=h-(l+1)*u;b+=`<rect x='${i*u}' y='${y}' width='${u+.5}' height='${h-y}' fill='#7a5230'/><rect x='${i*u}' y='${y}' width='${u+.5}' height='${u*.45}' fill='#5fae3a'/><rect x='${i*u}' y='${y+u*2.2}' width='${u+.5}' height='${h}' fill='#6f6f6f'/>`;
  if(r()<.17&&i>0&&i<n-2)b+=`<rect x='${i*u+u*.3}' y='${y-u*2}' width='${u*.4}' height='${u*2}' fill='#5a3d22'/><rect x='${i*u-u*.5}' y='${y-u*3.6}' width='${u*2}' height='${u*2}' fill='#2f7d2a'/><rect x='${i*u}' y='${y-u*4.4}' width='${u}' height='${u}' fill='#2f7d2a'/>`});return uri(w,h,b,1)}

export const LANDSCAPES = ["meadow","forest","peaks","rainy","winter","storm","aurora","sunset","ocean"];

/** the custom properties each landscape theme needs, in the order they are made */
export const ART = {
  "meadow": [
    "--s-clouds",
    "--s-hill-far",
    "--s-hill-near",
    "--s-grass",
    "--s-birds"
  ],
  "forest": [
    "--s-pine-far",
    "--s-pine-mid",
    "--s-pine-near"
  ],
  "peaks": [
    "--s-ridge-far",
    "--s-ridge-mid",
    "--s-ridge-near"
  ],
  "winter": [
    "--s-stars",
    "--s-snowhill",
    "--s-snowpines",
    "--s-drift"
  ],
  "aurora": [
    "--s-aur"
  ],
  "rainy": [],
  "storm": [],
  "sunset": [],
  "ocean": []
};

const MAKE = {
 '--s-clouds': () => clouds(1100,220,3,'rgba(255,255,255,.92)',7),
 '--s-hill-far': () => hills(1500,460,5,60,240,'#9ad58d',11),
 '--s-hill-near': () => hills(1300,300,4,40,150,'#5cb65c',23),
 '--s-grass': () => grass(340,170,5),
 '--s-birds': () => uri(84,34,"<g fill='none' stroke='#2c4257' stroke-width='2.2' stroke-linecap='round'><path d='M4 20Q12 8 20 18Q28 8 36 20'/><path d='M50 12Q56 4 62 10Q68 4 74 12'/></g>"),
 '--s-pine-far': () => pines(950,740,7,'#256a47',31,null,.55),
 '--s-pine-mid': () => pines(1140,620,7,'#123524',32,null,.5),
 '--s-pine-near': () => pines(1300,480,6,'#06140c',33,null,.55),
 '--s-ridge-far': () => ridge(1680,560,14,60,300,'#8b6aa6',3,'#f6e9f2'),
 '--s-ridge-mid': () => ridge(1500,420,12,50,230,'#56396f',8),
 '--s-ridge-near': () => pines(1200,270,9,'#1c1433',15,null,.35),
 '--s-stars': () => stars(600,400,60,44),
 '--s-snowhill': () => hills(1500,400,5,60,200,'#b5c2e6',41),
 '--s-snowpines': () => pines(1000,340,8,'#1d2d52',42,'#eef3ff',.4),
 '--s-drift': () => hills(1400,150,4,20,70,'#f1f5ff',43),
 '--s-aur': () => ridge(1000,150,10,20,90,'#0c1730',61),
};

/** { '--s-name': 'url("data:image/svg+xml,…")' } for a theme; {} for a theme without drawn layers */
export function assetsFor(id) {
  const out = {};
  for (const k of ART[id] || []) out[k] = MAKE[k]();
  return out;
}

export const isLandscape = (id) => LANDSCAPES.includes(id);
