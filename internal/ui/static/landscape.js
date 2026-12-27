// A deterministic landscape drawn locally. No image or font requests.
(() => {
  const canvas = document.querySelector('#landscape');
  const ctx = canvas.getContext('2d');
  if (!ctx) return;
  let timer;
  function paint() {
    const w = canvas.clientWidth, h = canvas.clientHeight;
    if (!w || !h) return;
    const scale = Math.min(2, window.devicePixelRatio || 1);
    canvas.width = w * scale;
    canvas.height = h * scale;
    ctx.scale(scale,scale);
    const dark = document.documentElement.dataset.theme === 'dark';
    let seed = 1729;
    const rand = () => (seed = (seed * 16807) % 2147483647) / 2147483647;
    const mix = (a,b,t) => a + (b-a)*t;
    const ink = (day,night) => dark ? night : day;
    function gradient(y0,y1,...colors) {
      const g = ctx.createLinearGradient(0,y0,0,y1);
      colors.forEach((c,i) => g.addColorStop(i/(colors.length-1),c));
      return g;
    }
    function disk(x,y,r,fill) {
      ctx.beginPath(); ctx.arc(x,y,r,0,2*Math.PI);
      ctx.fillStyle=fill; ctx.fill();
    }
    const horizon = .753*h, sunX = w*(w < 700 ? .78 : .71), sunY = h*.46;
    ctx.fillStyle = gradient(0,horizon,ink('#fbfcf9','#101f22'),ink('#f6f7ec','#1d363d'),ink('#fff0d6','#48616a'));
    ctx.fillRect(0,0,w,horizon);
    const glow = ctx.createRadialGradient(sunX,sunY,1,sunX,sunY,h*.68);
    glow.addColorStop(0,ink('#ffe4abac','#e2eee33b')); glow.addColorStop(1,ink('#ffe4ab00','#e2eee300'));
    disk(sunX,sunY,h*.68,glow);
    disk(sunX,sunY,Math.min(w*.055,h*.102),ink('#f7c780','#e4ead7'));
    if (dark) {
      for (let i=0;i<w/14;i++) disk(rand()*w,rand()*h*.47,rand()*.85,'#e1f5f380');
    }
    for (let i=0;i<65;i++) {
      const x=w*rand(), y=h*(.27+rand()*.32), length=w*(.01+rand()*.12);
      const cloud=ctx.createLinearGradient(x,y,x+length,y);
      cloud.addColorStop(0,'#fffffa00'); cloud.addColorStop(.5,ink('#fffffa77','#b4d9d814')); cloud.addColorStop(1,'#fffffa00');
      ctx.fillStyle=cloud; ctx.fillRect(x,y,length,rand()*h*.009);
    }
    function pine(x,y,size) {
      ctx.beginPath();
      ctx.moveTo(x,y-size);
      const width = size*(.115+rand()*.105);
      for (const side of [-1,1]) {
        ctx.moveTo(x,y-size);
        for (let j=1;j<=9;j++) {
          const r=j/10, tip=width*side*r*(.63+rand()*.58);
          ctx.lineTo(x+tip,y-size*(1-r-rand()*.07));
          ctx.lineTo(x+tip*.36,y-size*(1-r+.043));
        }
        ctx.lineTo(x,y);
        ctx.closePath();
      }
      ctx.fill();
      ctx.fillRect(x-size*.015,y-size*.55,size*.03,size*.58);
    }
    // Piecewise ridge lines, displaced at several spatial frequencies.
    function ridge(points,rough,colors,trees=0) {
      const noise = [12,34,85,225,600].map(n => Array.from({length:n+1},() => rand()-.5));
      function elevation(x) {
        let i=1;
        while (points[i][0]<x) i++;
        const a=points[i-1], b=points[i];
        let height=mix(a[1],b[1],(x-a[0])/(b[0]-a[0]));
        noise.forEach((line,k) => {
          const t=x*(line.length-1), j=Math.floor(t);
          height+=mix(line[j],line[j+1]??0,t-j)*rough*Math.pow(.54,k);
        });
        return height*h;
      }
      ctx.fillStyle=gradient(.33*h,horizon,...colors);
      ctx.beginPath(); ctx.moveTo(0,horizon);
      for (let i=0;i<=w;i++) ctx.lineTo(i,Math.min(horizon,elevation(i/w)));
      ctx.lineTo(w,horizon); ctx.fill();
      if (trees) {
        for (let x=0;x<w;x+=.8+rand()*2) {
          const y=elevation(x/w);
          if (y<horizon) pine(x,y+1,(.16+.84*rand())*trees*h*Math.min(1,(horizon-y)/42));
        }
      }
    }
    ridge([[0,.35],[.12,.46],[.21,.32],[.26,.46],[.31,.41],[.43,.55],[.52,.46],[.59,.54],[.65,.47],[.73,.56],[.82,.38],[.89,.48],[1,.22]],.094,
      [ink('#c4dbcf','#284851'),ink('#f2efdb','#54727c')]);
    ridge([[0,.44],[.08,.32],[.19,.53],[.26,.49],[.38,.61],[.45,.51],[.5,.61],[.56,.55],[.6,.61],[.67,.56],[.76,.66],[.94,.38],[1,.5]],.064,
      [ink('#afcec1','#1c3e49'),ink('#e9efdd','#3f626a')]);
    ridge([[0,.36],[.09,.49],[.16,.47],[.27,.64],[.36,.57],[.52,.71],[.63,.63],[.68,.68],[.77,.58],[.83,.55],[1,.33]],.056,
      [ink('#80b4a8','#15333c'),ink('#d8e6d8','#385763')],.013);
    ridge([[0,.45],[.12,.57],[.19,.56],[.3,.69],[.37,.66],[.46,.76],[.56,.71],[.61,.75],[.74,.7],[.86,.55],[.91,.58],[1,.41]],.034,
      [ink('#529588','#122e37'),ink('#aecfc0','#2b4e58')],.028);
    // Lake, diffuse reflection, and glints.
    ctx.fillStyle=gradient(horizon-1,h,ink('#d9e7d9','#315462'),ink('#b6d8cd','#173641'));
    ctx.fillRect(0,horizon-1,w,h);
    for (let i=0;i<w*1.4;i++) {
      const x=rand()*w, y=mix(horizon,h,rand());
      ctx.fillStyle=rand()>.5 ? ink('#fffff879','#b4e5ec18') : ink('#6aa89630','#112f392e');
      ctx.fillRect(x,y,rand()*w*.045,.3+rand()*.9);
    }
    for (let i=0;i<155;i++) {
      ctx.fillStyle=ink('#fff4d680','#c9ede54a');
      ctx.fillRect(sunX+(rand()-rand())*h*.29, mix(horizon,h,rand()),rand()*h*.1,rand()*1.55);
    }
    function shore(side,span,base,height,tree,color) {
      ctx.save();
      if (side) {ctx.translate(w,0);ctx.scale(-1,1);}
      const n=Math.ceil(span*w);
      ctx.fillStyle=color;
      for (let x=0;x<n;x++) {
        const t=1-x/n;
        const top=base*h-height*h*Math.pow(t,1.45)*(1+.055*Math.sin(x*.049)+.05*Math.sin(x*.018));
        ctx.fillRect(x,top,1.1,base*h-top+1);
        if (rand()<.53) pine(x,top+2,(rand()*.93+.15)*tree*h*Math.pow(t,.66));
        ctx.globalAlpha=.14;
        ctx.fillRect(x,base*h,1,rand()*t*height*h*.42);
        ctx.globalAlpha=1;
      }
      for (let i=0;i<22;i++) ctx.fillRect(0,(base+rand()*.018)*h,n*(.59+rand()*.48),rand()*.86);
      ctx.restore();
    }
    shore(false,.43,.758,.26,.068,ink('#73a99a','#1f4149'));
    shore(true,.35,.776,.245,.09,ink('#609989','#193941'));
    shore(false,.29,.834,.23,.18,ink('#448575','#123039'));
    shore(true,.23,.907,.285,.235,ink('#276659','#0b262d'));
    shore(false,.18,1.01,.293,.29,ink('#215c50','#092128'));
    // A small boat and a loose formation of swifts.
    ctx.fillStyle=ink('#326d63','#bdd4ca');
    const bx=w*.555, by=h*.852;
    ctx.beginPath();
    ctx.moveTo(bx-11,by);ctx.lineTo(bx+12,by);ctx.lineTo(bx+6,by+3);ctx.lineTo(bx-7,by+3);ctx.fill();
    ctx.fillRect(bx,by-22,.8,22);
    ctx.fillStyle=ink('#fff9e9','#bed5ca');
    ctx.beginPath();ctx.moveTo(bx-1,by-22);ctx.lineTo(bx-1,by-2);ctx.lineTo(bx-10,by-2);ctx.fill();
    ctx.beginPath();ctx.moveTo(bx+2,by-17);ctx.lineTo(bx+2,by-2);ctx.lineTo(bx+9,by-2);ctx.fill();
    ctx.strokeStyle=ink('#537970','#aec7c3');
    for (const [a,b,s] of [[.19,.206,8],[.227,.16,10],[.252,.227,6],[.276,.185,5],[.16,.253,4]]) {
      const x=a*w,y=b*h,k=w<600 ? s*.6:s;
      ctx.lineWidth=k*.15;ctx.beginPath();ctx.moveTo(x-k,y);
      ctx.quadraticCurveTo(x-.3*k,y+.05*k,x,y+.48*k);
      ctx.quadraticCurveTo(x+.33*k,y-.18*k,x+.95*k,y-.3*k);ctx.stroke();
    }
  }
  window.addEventListener('resize',() => { clearTimeout(timer); timer=setTimeout(paint,100); });
  window.addEventListener('paintscene',paint);
  paint();
})();
