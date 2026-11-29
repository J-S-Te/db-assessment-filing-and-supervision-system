/* GeoJSON 加载与等距投影：把衢州六区县边界投到平面坐标（供 3D 挤出） */

export async function loadGeo(url) {
  const res = await fetch(url);
  if (!res.ok) throw new Error('GeoJSON 加载失败：HTTP ' + res.status);
  return res.json();
}

function eachRing(geom, fn) {
  if (geom.type === 'Polygon') {
    geom.coordinates.forEach((ring, i) => ring.forEach((pt) => fn(pt, i)));
  } else if (geom.type === 'MultiPolygon') {
    geom.coordinates.forEach((poly) => poly.forEach((ring, i) => ring.forEach((pt) => fn(pt, i))));
  }
}

/* 鞋带公式求多边形质心与面积 */
function ringCentroid(ring) {
  let a = 0, cx = 0, cy = 0;
  for (let i = 0; i < ring.length; i++) {
    const [x1, y1] = ring[i];
    const [x2, y2] = ring[(i + 1) % ring.length];
    const cross = x1 * y2 - x2 * y1;
    a += cross;
    cx += (x1 + x2) * cross;
    cy += (y1 + y2) * cross;
  }
  a /= 2;
  if (Math.abs(a) < 1e-9) {
    const n = ring.length;
    return { area: 0, c: ring.reduce((s, p) => [s[0] + p[0] / n, s[1] + p[1] / n], [0, 0]) };
  }
  return { area: Math.abs(a), c: [cx / (6 * a), cy / (6 * a)] };
}

/*
 * 输入 GeoJSON FeatureCollection，输出按区县聚合的多边形组：
 * { districts: [{ name, code, polys, centroid }], metersPerUnit }
 * 坐标系：x 向东，y 向北，地图整体宽度归一到 TARGET。
 * metersPerUnit 为投影后每个坐标单位对应的真实地面距离（米），供比例尺换算。
 */
export function projectDistricts(geo, target = 34) {
  const feats = (geo.features || []).filter((f) => f.properties && f.properties.name);
  if (!feats.length) throw new Error('GeoJSON 中没有可用区县要素');

  /* 全局投影范围 */
  let minLo = 1e9, maxLo = -1e9, minLa = 1e9, maxLa = -1e9;
  feats.forEach((f) => eachRing(f.geometry, ([lo, la]) => {
    if (lo < minLo) minLo = lo;
    if (lo > maxLo) maxLo = lo;
    if (la < minLa) minLa = la;
    if (la > maxLa) maxLa = la;
  }));
  const midLa = (minLa + maxLa) / 2;
  const kx = Math.cos((midLa * Math.PI) / 180);
  const spanX = (maxLo - minLo) * kx;
  const s = target / spanX;

  const out = feats.map((f) => {
    const { name, code } = f.properties;
    const polys = [];
    const polygons =
      f.geometry.type === 'MultiPolygon'
        ? f.geometry.coordinates
        : [f.geometry.coordinates];
    polygons.forEach((poly) => {
      const [outerLL, ...holeLLs] = poly;
      const outer = outerLL.map(([lo, la]) => [(lo - ((minLo + maxLo) / 2)) * kx * s, (la - midLa) * s]);
      const holes = holeLLs.map((h) => h.map(([lo, la]) => [(lo - ((minLo + maxLo) / 2)) * kx * s, (la - midLa) * s]));
      polys.push({ outer, holes });
    });

    /* 用最大外环的质心作代表点 */
    let best = { area: -1, c: [0, 0] };
    polys.forEach(({ outer }) => {
      const r = ringCentroid(outer);
      if (r.area > best.area) best = r;
    });
    return { name, code: code || '', polys, centroid: best.c };
  });

  const spanMeters = (maxLo - minLo) * 111320 * kx;
  return { districts: out, metersPerUnit: spanMeters / target };
}
