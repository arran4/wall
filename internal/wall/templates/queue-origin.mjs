// Context is only a bounded, untrusted read-only navigation hint. The server
// validates the query, internal path and current principal on every use.
const cardPath=/^\/cards\/[a-f0-9]{32}(?:\/fork|\/parent-context)?$/;
const validToken=t=>typeof t==="string"&&t.length>0&&t.length<=24000&&/^[A-Za-z0-9_-]+$/.test(t);
export function splitCardOrigin(raw,base,preferred=""){
 const u=new URL(raw,base),card=u.origin===new URL(base).origin&&cardPath.test(u.pathname);
 if(!card)return {url:u.href,origin:"",card:false};
 const token=u.searchParams.get("origin")||preferred||"";
 u.searchParams.delete("origin");
 return {url:u.href,origin:validToken(token)?token:"",card:true};
}
export function originHistory(scope,raw,base,token){
 const split=splitCardOrigin(raw,base,token),u=new URL(split.url);
 return split.card&&scope&&split.origin?{wallScope:scope,wallPath:u.pathname+u.search,wallOrigin:split.origin}:{};
}
export function historyOrigin(state,scope,raw,base){
 const split=splitCardOrigin(raw,base),u=new URL(split.url);
 if(split.card&&state?.wallScope===scope&&state.wallPath===u.pathname+u.search&&validToken(state.wallOrigin))return state.wallOrigin;
 return "";
}
export function fragmentHeaders(token){
 return {"X-Wall-Fragment":"1",...(validToken(token)?{"X-Wall-Origin":token}:{})};
}

export function queueReturnDestination(raw,base){
 try{
  const u=new URL(raw,base);
  if(u.origin!==new URL(base).origin||u.hash||u.username||u.password||
     !(u.pathname==="/"||/^\/collections\/[^/]+$/.test(u.pathname)||/^\/groups\/[a-f0-9]{32}$/.test(u.pathname))||
     !u.searchParams.has("q")||[...u.searchParams.keys()].some(k=>k!=="q"))return "";
  return u.pathname+u.search;
 }catch{return ""}
}
