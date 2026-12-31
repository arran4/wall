// Use the WebAuthn browser API; the server verifies the signed credential.
const supported=window.isSecureContext&&typeof PublicKeyCredential==="function"&&navigator.credentials;
const decode=s=>Uint8Array.from(atob(s.replace(/-/g,"+").replace(/_/g,"/")),c=>c.charCodeAt(0));
const encode=v=>btoa(String.fromCharCode(...new Uint8Array(v))).replace(/\+/g,"-").replace(/\//g,"_").replace(/=+$/,"");
function publicKey(options,register){
 const key=options.publicKey;
 if(register&&PublicKeyCredential.parseCreationOptionsFromJSON)return PublicKeyCredential.parseCreationOptionsFromJSON(key);
 if(!register&&PublicKeyCredential.parseRequestOptionsFromJSON)return PublicKeyCredential.parseRequestOptionsFromJSON(key);
 key.challenge=decode(key.challenge);
 if(register)key.user.id=decode(key.user.id);
 for(const item of key.excludeCredentials||key.allowCredentials||[])item.id=decode(item.id);
 return key;
}
function credentialJSON(credential){
 if(credential.toJSON)return credential.toJSON();
 const r=credential.response,response={};
 for(const name of ["clientDataJSON","attestationObject","authenticatorData","signature","userHandle"])if(r[name]!=null)response[name]=encode(r[name]);
 if(r.getTransports)response.transports=r.getTransports();
 return {id:credential.id,rawId:encode(credential.rawId),type:credential.type,response,clientExtensionResults:credential.getClientExtensionResults()};
}
async function post(url,values,allowFactor=false){
 const response=await fetch(url,{method:"POST",credentials:"same-origin",body:new URLSearchParams(values)});
 if(allowFactor&&response.status===422){const result=await response.json();if(result.factor_required)return result;}
 if(response.status===429)throw Error("Wait a second and try again.");
 if(!response.ok)throw Error("Passkey could not be verified. Check your credentials and try again.");
 return response.json();
}
function field(form,key){return form.elements.namedItem(key)?.value||""}
// An assertion that has already been verified can be retried with a new
// factor until its server-side challenge expires or is consumed. Keep it
// only in this page's memory, never browser storage.
const pendingFactors=new WeakMap();
function showFactor(form,button){
 let input=form.elements.namedItem("factor");
 if(!input){
  const label=document.createElement("label");
  label.dataset.loginFactor="";
  label.textContent="Authenticator or unused recovery code";
  input=document.createElement("input");
  input.name="factor"; input.required=true; input.autocomplete="one-time-code";input.maxLength=32;
  label.append(input);button.before(label);
 }
 input.value="";input.focus();
}
async function run(form,button,register){
 const status=form.querySelector("[data-passkey-status]");
 if(button.disabled)return;
 button.disabled=true;status.textContent="Waiting for your passkey…";
 try{
  let pending=!register&&pendingFactors.get(form);
  if(pending&&pending.values.username!==field(form,"username")){
   pendingFactors.delete(form);pending=null;button.textContent="Sign in with passkey";
  }
  if(!pending){
   const data=register?{csrf:field(form,"csrf"),current:field(form,"current"),factor:field(form,"factor"),name:field(form,"name")}:{username:field(form,"username"),oauth:field(form,"oauth"),next:field(form,"next")};
   if(!register&&!data.username)throw Error("Enter your username first.");
   const begin=await post(register?form.action:button.dataset.begin,data);
   const key=publicKey(begin.options,register);
   const start=Date.now();
   const credential=register?await navigator.credentials.create({publicKey:key}):await navigator.credentials.get({publicKey:key});
   if(!credential)throw Error("No passkey selected.");
   // Separate rate-limited login attempts even with a fast authenticator.
   if(!register)await new Promise(resolve=>setTimeout(resolve,Math.max(0,1100-(Date.now()-start))));
   pending={url:begin.finish, values:{challenge:begin.challenge,credential:JSON.stringify(credentialJSON(credential)),csrf:field(form,"csrf"),username:field(form,"username"),oauth:field(form,"oauth"),next:field(form,"next")}};
  }
  const values={...pending.values,factor:field(form,"factor"),remember:form.elements.remember?.checked?"1":""};
  const finish=await post(pending.url,values,!register);
  if(finish.factor_required){
   pendingFactors.set(form,pending);
   showFactor(form,button);
   button.textContent="Verify code";
   status.textContent=values.factor?"Code was not accepted. Enter a new code and select Verify code.":"Your passkey was verified. Enter your authenticator or recovery code and select Verify code.";
   return;
  }
  pendingFactors.delete(form);
  location.assign(finish.redirect);
 }catch(e){pendingFactors.delete(form);if(!register)button.textContent="Sign in with passkey";status.textContent=e.message||"Passkey operation cancelled."}
 finally{button.disabled=false}
}

if(supported){
 const show=()=>document.querySelectorAll("[data-passkey-login],[data-passkey-register]").forEach(e=>e.hidden=false);
 show();new MutationObserver(show).observe(document.documentElement,{childList:true,subtree:true});
 document.addEventListener("click",e=>{const button=e.target.closest("[data-passkey-login]");if(button){e.preventDefault();run(button.form,button,false)}});
 document.addEventListener("submit",e=>{if(e.target.matches("form[data-passkey-register]")){e.preventDefault();if(e.target.reportValidity())run(e.target,e.submitter||e.target.querySelector("button"),true)}});
}
