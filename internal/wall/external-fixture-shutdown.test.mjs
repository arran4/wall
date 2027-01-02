import assert from 'node:assert/strict';
import {once} from 'node:events';
import {createServer} from 'node:http';
import {connect} from 'node:net';
import test from 'node:test';
import {trackFixtureShutdown} from '../../scripts/test-external-links-browser.mjs';

test('external browser fixture shuts down with unfinished HTTP preconnections', {timeout: 5000}, async () => {
  const external=createServer((_req,res)=>res.end('fixture'));
  const shutdown=trackFixtureShutdown(external);
  external.listen(0,'127.0.0.1');
  await once(external,'listening');
  const sockets=[];
  try {
    for(const partial of ['', 'GET /external-link-proof HTTP/1.1\r\n']) {
      const accepted=once(external,'connection');
      const client=connect(external.address().port,'127.0.0.1');
      sockets.push(client);
      await once(client,'connect');
      await accepted;
      if(partial)client.write(partial);
    }
    const disconnected=sockets.map(socket=>new Promise((resolve,reject)=>{
      socket.once('close',resolve);
      // An explicitly destroyed partial request may close with an expected TCP reset.
      socket.once('error',error=>{if(error.code!=='ECONNRESET')reject(error);});
    }));
    await shutdown();
    await Promise.all(disconnected);
    assert.equal(external.listening,false);
    assert.ok(sockets.every(socket=>socket.destroyed));
  } finally {
    for(const socket of sockets)socket.destroy();
    if(external.listening)external.close();
  }
});
