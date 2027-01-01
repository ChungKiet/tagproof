import {describe,expect,it} from 'vitest';
import {metaPurchases} from '../../src/report/meta.js';
const purchase=(eventId:string,trackingId='test',value:string|number='20.00',currency='USD')=>({
  eventId,trackingId,destination:'meta' as const,event:'Purchase',params:{value,currency}
});

describe('Meta purchase proof',()=>{
  it('distinguishes absent capture and empty capture',()=>{
    expect(metaPurchases([purchase('a')])).toBeUndefined();
    expect(metaPurchases([purchase('a')],[])).toMatchObject({unmatched:1,paired:0});
    expect(metaPurchases([],[])).toBeUndefined();
  });
  it('compares only unambiguous pairs, without disclosing identifiers',()=>{
    const proof=metaPurchases([purchase('private-a'),purchase('b'),purchase('b'),purchase('c'),purchase('')],
      [purchase('private-a','test',20,'usd'),purchase('b'),purchase('c','other')]);
    expect(proof).toEqual({browser:5,server:3,paired:1,missingId:1,repeated:1,unmatched:2,different:0,unknown:0});
    expect(JSON.stringify(proof)).not.toContain('private-a');
  });
  it('does not pair masked placeholders',()=>{
    const rows=[purchase('[redacted]'),purchase('id','***')];
    expect(metaPurchases(rows,rows)).toMatchObject({paired:0,missingId:4});
  });
  it('flags disagreement and incomplete values separately',()=>{
    const p=metaPurchases(['a','b','c'].map(x=>purchase(x)),
      [purchase('a','test',0),purchase('b','test',20,'VND'),purchase('c','test','')]);
    expect(p).toMatchObject({paired:3,different:2,unknown:1});
  });
});
