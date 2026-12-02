// The 3D backgrounds: nine scenes, each one WebGL 1 fragment shader, no models and no textures.
//   SH[id] = { n: name, t0: time shift for a good first frame, f: the shader }
//   glMake(canvas, id) -> { draw(t, [r, g, b]), kill() } or null when WebGL or the shader is not available.
//   t is seconds, [r, g, b] the accent 0..255; the size of the frame is the size of the canvas.
/* eslint-disable */
/* =====================================================================
   3D-ФОНЫ. Каждая сцена — один фрагментный шейдер WebGL, без моделей
   и текстур. R — размер холста, T — время, A — цвет акцента.
   ===================================================================== */
export const GLH=`precision highp float;uniform vec2 R;uniform float T;uniform vec3 A;
float h21(vec2 p){p=fract(p*vec2(123.34,456.21));p+=dot(p,p+45.32);return fract(p.x*p.y);}
float ns(vec2 p){vec2 i=floor(p),f=fract(p);f=f*f*(3.-2.*f);
 return mix(mix(h21(i),h21(i+vec2(1.,0.)),f.x),mix(h21(i+vec2(0.,1.)),h21(i+vec2(1.,1.)),f.x),f.y);}
float fbm(vec2 p){float a=.5,s=0.;for(int i=0;i<5;i++){s+=a*ns(p);p=p*2.03+vec2(17.1,9.2);a*=.5;}return s;}
`;
export const SH={
/* вода до горизонта: плоскость, нормали волн, отражение неба по Френелю */
sea:{n:'Океан на закате',t0:20,f:`
vec3 sky(vec3 d){vec3 sd=normalize(vec3(0.,.11,1.));float s=max(dot(d,sd),0.);
 vec3 c=mix(vec3(1.,.55,.27),vec3(.2,.11,.38),smoothstep(-.02,.5,d.y));c=mix(c,vec3(.04,.04,.15),smoothstep(.35,1.,d.y));
 c+=vec3(1.,.5,.2)*pow(s,20.)*.7+vec3(1.,.92,.75)*pow(s,700.)*5.;
 float cl=fbm(d.xz/(d.y+.3)*1.5+vec2(T*.015,0.));
 c=mix(c,vec3(1.,.6,.45)*(.35+.75*pow(s,3.)),smoothstep(.48,.82,cl)*smoothstep(0.,.2,d.y)*.6);return c;}
float wh(vec2 p){return fbm(p*.42+vec2(T*.09,T*.15))+.3*fbm(p*1.9-vec2(T*.2,T*.08));}
void main(){vec2 uv=(gl_FragCoord.xy*2.-R)/R.y;vec3 ro=vec3(0.,1.25,0.),rd=normalize(vec3(uv.x,uv.y+.1,1.55));vec3 c;
 if(rd.y<0.){float t=-ro.y/rd.y;vec2 p=ro.xz+rd.xz*t;float e=.03+t*.006,h=wh(p);
  vec3 n=normalize(vec3((h-wh(p+vec2(e,0.)))/e*.5,1.,(h-wh(p+vec2(0.,e)))/e*.5));
  n=normalize(mix(n,vec3(0.,1.,0.),smoothstep(0.,70.,t)*.8));
  vec3 r=reflect(rd,n);r.y=abs(r.y)+.02;r=normalize(r);float f=.03+.97*pow(1.-max(dot(-rd,n),0.),5.);
  c=mix(mix(vec3(.02,.06,.12),A*.2,.3),sky(r),f);
  c=mix(c,sky(normalize(vec3(rd.x,.01,rd.z))),smoothstep(8.,110.,t)*.85);}
 else c=sky(rd);
 gl_FragColor=vec4(pow(c,vec3(.92)),1.);}`},
/* полёт над сеткой между гор: трассировка поля высот */
synth:{n:'Неоновая долина',t0:3,f:`
float th(vec2 p){float m=smoothstep(1.6,8.,abs(p.x));return m*(ns(p*.33)*3.4+ns(p*.9)*.8);}
void main(){vec2 uv=(gl_FragCoord.xy*2.-R)/R.y;vec3 ro=vec3(0.,1.15,T*3.),rd=normalize(vec3(uv.x,uv.y+.12,1.45));
 vec3 hz=vec3(.5,.08,.5);vec3 c=mix(hz,vec3(.03,.01,.1),smoothstep(-.05,.6,rd.y));
 vec2 sg=uv*55.;float sh=h21(floor(sg));c+=step(.975,sh)*smoothstep(.45,0.,length(fract(sg)-.5))*smoothstep(.0,.3,rd.y)*(.5+.5*sin(T*2.+sh*60.));
 vec2 su=uv-vec2(0.,.18);float sd=length(su);
 float cut=step(0.,sin(su.y*46.-T*1.2)+su.y*7.+1.15);
 vec3 sc=mix(vec3(1.,.15,.55),vec3(1.,.9,.3),smoothstep(-.4,.4,su.y));
 c=mix(c,sc,smoothstep(.43,.42,sd)*cut);c+=vec3(1.,.25,.55)*exp(-sd*3.2)*.35;
 float t=.2;float tp=.2;float hit=0.;vec3 p=ro;
 for(int i=0;i<60;i++){p=ro+rd*t;float d=p.y-th(p.xz);if(d<.004*t){hit=1.;break;}tp=t;t+=d*.55+.012*t;if(t>55.)break;}
 if(hit>.5){for(int i=0;i<5;i++){float tm=(tp+t)*.5;p=ro+rd*tm;if(p.y-th(p.xz)<0.)t=tm;else tp=tm;}p=ro+rd*t;
  vec2 g=abs(fract(p.xz*.5)-.5);float w=.035+t*.0035;float ln=smoothstep(w,0.,min(g.x,g.y));
  vec3 col=vec3(.03,.0,.07)+mix(A,vec3(.2,.9,1.),.25)*ln*1.5+vec3(.5,.1,.5)*p.y*.06;
  c=mix(col,hz,1.-exp(-t*.045));}
 gl_FragColor=vec4(c,1.);}`},
/* труба из светящихся плит */
tunnel:{n:'Туннель',t0:0,f:`
void main(){vec2 uv=(gl_FragCoord.xy*2.-R)/R.y;uv+=vec2(sin(T*.37),cos(T*.29))*.2;
 float r=length(uv)+.0001,a=atan(uv.y,uv.x);float z=.7/r+T*1.3;
 vec2 g=vec2(a/6.2831853*14.,z*1.6);vec2 id=floor(g),f=fract(g);
 float e=min(min(f.x,1.-f.x),min(f.y,1.-f.y));float ln=smoothstep(.07,0.,e);
 float hh=h21(id);float fl=pow(max(0.,sin(hh*6.28+T*1.7)),10.)*step(.55,h21(id+7.3));
 vec3 c=vec3(.012,.016,.035)+A*ln*.9+mix(A,vec3(1.),.35)*fl*(.4+.6*smoothstep(.0,.3,e));
 c*=smoothstep(0.,.55,r);c+=mix(A,vec3(1.),.5)*exp(-r*7.)*.9;
 gl_FragColor=vec4(c,1.);}`},
/* слипающиеся шары с зеркальной поверхностью */
metal:{n:'Жидкий металл',t0:5,f:`
float smin(float a,float b,float k){float h=clamp(.5+.5*(b-a)/k,0.,1.);return mix(b,a,h)-k*h*(1.-h);}
float map(vec3 p){float d=100.;for(int i=0;i<6;i++){float f=float(i);
 vec3 c=vec3(sin(T*.45+f*1.7)*1.7,cos(T*.38+f*2.3)*.95,sin(T*.3+f*1.1)*.8);
 d=smin(d,length(p-c)-(.56+.14*sin(f*3.+T*.25)),.8);}return d;}
vec3 env(vec3 d){float y=d.y*.5+.5;vec3 c=mix(vec3(.015,.015,.04),A*.85,pow(y,2.4));
 c+=vec3(1.,.5,.8)*pow(max(dot(d,normalize(vec3(.6,.35,-.5))),0.),7.)*.8;
 c+=vec3(.3,.65,1.)*pow(max(dot(d,normalize(vec3(-.7,.15,.3))),0.),5.)*.55;
 c+=vec3(1.,.97,.92)*smoothstep(.55,.9,d.y)*(.6+.4*sin(d.x*5.+1.))*.85;
 c+=.1*sin(vec3(0.,2.1,4.2)+d.x*4.+d.y*3.+T*.25);return max(c,0.);}
void main(){vec2 uv=(gl_FragCoord.xy*2.-R)/R.y;vec3 ro=vec3(0.,0.,-3.7),rd=normalize(vec3(uv,1.5));
 float t=0.;float hit=0.;for(int i=0;i<52;i++){float d=map(ro+rd*t);if(d<.004){hit=1.;break;}t+=d;if(t>9.)break;}
 vec3 c=mix(vec3(.012,.014,.035),A*.16,smoothstep(1.4,0.,length(uv-vec2(.2,.1))));
 if(hit>.5){vec3 p=ro+rd*t;vec2 e=vec2(.012,0.);
  vec3 n=normalize(vec3(map(p+e.xyy)-map(p-e.xyy),map(p+e.yxy)-map(p-e.yxy),map(p+e.yyx)-map(p-e.yyx)));
  vec3 r=reflect(rd,n);float f=pow(1.-max(dot(-rd,n),0.),3.);
  c=env(r)*(.95+.6*f)+f*.25+(.5+.5*cos(6.2832*(f*1.3+vec3(0.,.33,.67))))*f*.4;}
 gl_FragColor=vec4(c,1.);}`},
/* три слоя облаков под камерой, солнце у горизонта */
clouds:{n:'Над облаками',t0:40,f:`
void main(){vec2 uv=(gl_FragCoord.xy*2.-R)/R.y;vec3 rd=normalize(vec3(uv.x,uv.y-.08,1.35));vec3 sd=normalize(vec3(.3,.13,1.));
 float s=max(dot(rd,sd),0.);vec3 hzc=vec3(1.,.76,.58);
 vec3 c=mix(hzc,vec3(.2,.4,.85),smoothstep(-.02,.55,rd.y));c+=vec3(1.,.8,.5)*pow(s,9.)*.5+vec3(1.)*pow(s,500.)*3.;
 if(rd.y<0.){c=mix(hzc,vec3(.5,.62,.86),smoothstep(0.,-.5,rd.y));
  for(int i=0;i<3;i++){float L=2.-float(i);float t=-(.45+L*.55)/rd.y;vec2 p=rd.xz*t+vec2(T*.12,T*.3)*(1.+.25*(2.-L))+L*7.3;
   float d0=fbm(p*.5),d1=fbm(p*.5+sd.xz*.35);float dens=smoothstep(.4,.72,d0);
   float lit=clamp((d0-d1)*5.+.58,0.,1.);
   vec3 col=mix(vec3(.4,.43,.7),vec3(1.,.95,.88),lit)+vec3(1.,.6,.3)*pow(s,6.)*.25;
   col=mix(col,hzc,1.-exp(-t*.06));c=mix(c,col,dens*exp(-t*.012));}}
 gl_FragColor=vec4(c,1.);}`},
/* наклонённый спиральный диск и три слоя звёзд */
galaxy:{n:'Галактика',t0:0,f:`
void main(){vec2 uv=(gl_FragCoord.xy*2.-R)/R.y;vec3 c=vec3(.008,.01,.028)+A*.05*fbm(uv*1.4+T*.01);
 for(int i=0;i<3;i++){float fi=float(i);vec2 g=uv*(38.+fi*44.)+fi*13.7;vec2 id=floor(g),f=fract(g)-.5;float h=h21(id);
  vec2 o=(vec2(h21(id+3.1),h21(id+7.7))-.5)*.7;
  c+=vec3(.8,.9,1.)*smoothstep(.1,0.,length(f-o))*step(.84,h)*(.55+.45*sin(T*(1.+h*3.)+h*50.))*(1.-fi*.25);}
 float ca=cos(.45),sa=sin(.45);vec2 p=vec2(uv.x*ca-uv.y*sa,uv.x*sa+uv.y*ca)*.72;p.y*=2.35;
 float r=length(p),a=atan(p.y,p.x)+T*.05;
 float arm=pow(.5+.5*sin(2.*a-5.2*log(r+.07)),2.);
 float n=fbm(vec2(cos(a),sin(a))*r*5.+arm);
 float b=exp(-r*2.1)*(.2+arm*1.15)*(.45+1.1*n);
 vec3 col=mix(mix(A,vec3(.45,.6,1.),.35),vec3(1.,.78,.55),exp(-r*3.2));
 c+=col*b*1.25+vec3(1.,.92,.8)*exp(-r*10.)*1.5;
 c+=vec3(1.)*step(.9,h21(floor(p*70.)))*arm*exp(-r*2.5)*.5;
 gl_FragColor=vec4(c,1.);}`},
/* ленты сияния слоями по высоте над силуэтом гор */
aurora:{n:'Сияние',t0:8,f:`
void main(){vec2 uv=(gl_FragCoord.xy*2.-R)/R.y;vec3 rd=normalize(vec3(uv.x,uv.y+.62,1.25));
 vec3 c=mix(vec3(.02,.06,.13),vec3(0.,.01,.04),clamp(rd.y*1.3,0.,1.));
 vec2 sg=uv*70.;float sh=h21(floor(sg));c+=step(.988,sh)*smoothstep(.45,0.,length(fract(sg)-.5))*(.5+.5*sin(T*2.+sh*40.))*.8;
 vec3 base=mix(vec3(.15,1.,.6),A,.45);vec3 au=vec3(0.);
 float jit=h21(gl_FragCoord.xy*.37);
 for(int i=0;i<22;i++){float fi=float(i);float t=(2.+(fi+jit)*.12)/max(rd.y,.03);vec3 p=rd*t;
  float n=ns(vec2(p.x*.33+ns(p.xz*.11+T*.03)*3.2,p.z*.07+T*.05));
  float band=pow(max(0.,1.-abs(n-.5)*5.5),3.);
  au+=mix(base,vec3(.65,.25,.95),fi/22.)*band*exp(-t*.03)*(1.-fi/28.);}
 c+=au*.27;
 float mh=-.66+.42*fbm(vec2(uv.x*1.5+4.,2.));float mh2=-.8+.3*fbm(vec2(uv.x*2.6+9.,5.));
 c=mix(c,vec3(.02,.05,.09)+au*.012,smoothstep(mh+.006,mh,uv.y));c=mix(c,vec3(.006,.012,.025),smoothstep(mh2+.006,mh2,uv.y));
 gl_FragColor=vec4(c,1.);}`},
/* звёзды летят навстречу: в каждом угловом секторе своя звезда со шлейфом */
warp:{n:'Сквозь звёзды',t0:0,f:`
void main(){vec2 uv=(gl_FragCoord.xy*2.-R)/R.y;uv-=vec2(sin(T*.21),cos(T*.17))*.12;
 float r=length(uv)+.0001,a=atan(uv.y,uv.x)/6.2831853+.5;
 vec3 c=vec3(0.,.004,.022)+mix(A,vec3(.5,.6,1.),.4)*.16*exp(-r*2.4);
 for(int i=0;i<5;i++){float fi=float(i);float n=70.+fi*37.;float ci=floor(a*n);
  float h=h21(vec2(ci,fi*7.3+1.)),h2=h21(vec2(ci+3.,fi*5.1));
  float z=fract(h*17.+T*(.1+h2*.22));float rr=.03+z*z*2.2;float len=.01+z*z*.34;
  float tail=smoothstep(rr-len,rr,r)*step(r,rr);
  float w=abs(fract(a*n)-.5)/n*6.2831853*r;
  float thin=smoothstep(.0016+.0045*z,0.,w);
  c+=mix(vec3(1.),mix(A,vec3(.55,.7,1.),.35),h2)*tail*thin*(.25+z*1.5)*step(.3,h);}
 gl_FragColor=vec4(c,1.);}`},
/* волнующаяся поверхность из светящихся точек */
dots:{n:'Волны',t0:0,f:`
float hf(vec2 p){return sin(p.x*.6+T*.7)*.35+sin(p.y*.5+p.x*.3+T*.5)*.35+ns(p*.4+T*.1)*.7;}
void main(){vec2 uv=(gl_FragCoord.xy*2.-R)/R.y;vec3 ro=vec3(0.,2.6,T*.8),rd=normalize(vec3(uv.x,uv.y-.42,1.35));
 vec3 c=mix(vec3(.01,.014,.04),A*.16,smoothstep(.75,-.2,uv.y)*.6);
 float t=.6;float hit=0.;vec3 p=ro;
 for(int i=0;i<44;i++){p=ro+rd*t;float d=p.y-hf(p.xz);if(d<.02){hit=1.;break;}t+=d*.6;if(t>42.)break;}
 if(hit>.5){vec2 g=fract(p.xz*3.2)-.5;float dt=smoothstep(.17,.05,length(g));float hh=smoothstep(-.2,1.3,p.y);
  c+=mix(A,vec3(1.),hh*.8)*dt*exp(-t*.055)*(.5+hh*2.2);c+=A*(.03+.2*hh*hh)*exp(-t*.07);}
 gl_FragColor=vec4(c,1.);}`}
};
export function glMake(cv,id){let gl=null;try{gl=cv.getContext('webgl',{antialias:false,alpha:false,powerPreference:'low-power'})}catch(e){}if(!gl)return null;
 const sh=(t,s)=>{const o=gl.createShader(t);gl.shaderSource(o,s);gl.compileShader(o);if(!gl.getShaderParameter(o,gl.COMPILE_STATUS)){console.error('shader '+id+': '+gl.getShaderInfoLog(o));return null}return o};
 const v=sh(gl.VERTEX_SHADER,'attribute vec2 p;void main(){gl_Position=vec4(p,0.,1.);}'),f=sh(gl.FRAGMENT_SHADER,GLH+SH[id].f);if(!v||!f)return null;
 const pr=gl.createProgram();gl.attachShader(pr,v);gl.attachShader(pr,f);gl.linkProgram(pr);
 if(!gl.getProgramParameter(pr,gl.LINK_STATUS)){console.error('link '+id+': '+gl.getProgramInfoLog(pr));return null}
 gl.useProgram(pr);gl.bindBuffer(gl.ARRAY_BUFFER,gl.createBuffer());gl.bufferData(gl.ARRAY_BUFFER,new Float32Array([-1,-1,3,-1,-1,3]),gl.STATIC_DRAW);
 const l=gl.getAttribLocation(pr,'p');gl.enableVertexAttribArray(l);gl.vertexAttribPointer(l,2,gl.FLOAT,false,0,0);
 const uR=gl.getUniformLocation(pr,'R'),uT=gl.getUniformLocation(pr,'T'),uA=gl.getUniformLocation(pr,'A');
 return {draw(t,a){gl.viewport(0,0,cv.width,cv.height);gl.uniform2f(uR,cv.width,cv.height);gl.uniform1f(uT,t);gl.uniform3f(uA,a[0]/255,a[1]/255,a[2]/255);gl.drawArrays(gl.TRIANGLES,0,3)},
  kill(){const e=gl.getExtension('WEBGL_lose_context');if(e)e.loseContext()}}}

/** Сцены в порядке галереи: [{ id, name }] */
export const SCENES = Object.keys(SH).map((id) => ({ id, name: SH[id].n }));
