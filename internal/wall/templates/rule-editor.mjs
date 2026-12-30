// Group editor only frames the existing DSL. The server parser is the sole
// authority for Boolean expressions, actions and previews.
export function splitRuleText(text){
 const out={source:[],target:[],actions:[]};let section=0;
 for(const raw of text.trim().split(/\r?\n/)){
  const line=raw.trim();if(!line)continue;
  if(section===0&&line.toLowerCase()==="if"){section=1;continue}
  if(section===1&&line.toLowerCase()==="then"){section=2;continue}
  if(!line.startsWith("- ")||!section)return null;
  const bullet=line.slice(2).trim();
  if(section===2){out.actions.push(bullet);continue}
  const m=/^(source|target)\s*:\s*(.*)$/i.exec(bullet);
  if(!m||!m[2])return null;out[m[1].toLowerCase()].push(m[2]);
 }
 return section===2?out:null;
}
export function joinRuleText(source,target,actions){
 const lines=s=>s.split(/\r?\n/).map(x=>x.trim()).filter(Boolean);
 return ["if",...lines(source).map(x=>" - Source: "+x),...lines(target).map(x=>" - Target: "+x),"then",...lines(actions).map(x=>" - "+x)].join("\n");
}
export function markRuleError(form,message,focus=false){
 const raw=form.elements.rule_text,fields=[raw,...form.querySelectorAll("[data-rule-source],[data-rule-target],[data-rule-actions]")];
 for(const field of fields)field.removeAttribute("aria-invalid");
 if(!message)return;
 raw.setAttribute("aria-invalid","true");
 const n=Number(/line (\d+)/i.exec(message)?.[1]);
 if(!n)return;
 const lines=raw.value.split("\n"),line=lines[n-1]||"";
 const endpoint=/^\s*-\s*(source|target)\s*:/i.exec(line)?.[1]?.toLowerCase();
 const field=endpoint?form.querySelector("[data-rule-"+endpoint+"]"):lines.slice(0,n).some(x=>x.trim().toLowerCase()==="then")?form.querySelector("[data-rule-actions]"):null;
 field?.setAttribute("aria-invalid","true");
 if(focus){const advanced=raw.closest("details[data-rule-advanced]");if(advanced)advanced.open=true;raw.focus();const start=lines.slice(0,n-1).reduce((sum,x)=>sum+x.length+1,0);raw.setSelectionRange(start,start+line.length)}
}
export function openRuleEditor(form){
 const life=new AbortController(),listen=(node,event,fn)=>node.addEventListener(event,fn,{signal:life.signal});
 const raw=form.elements.rule_text,structured=form.querySelector("[data-rule-structured]"),
  source=form.querySelector("[data-rule-source]"),target=form.querySelector("[data-rule-target]"),actions=form.querySelector("[data-rule-actions]"),
  preset=form.querySelector("[data-rule-preset]"),preview=form.querySelector("[data-rule-preview]"),error=form.querySelector("[data-rule-error]");
 const endpoint="/cards/"+encodeURIComponent(form.dataset.ruleCard)+"/relations/";
 let previewTimer,previewRequest,searchTimer,searchRequest;
 structured.hidden=false;error.hidden=true;preset.value="";
 const sync=()=>{
  const fields=splitRuleText(raw.value);source.disabled=target.disabled=actions.disabled=!fields;
  if(!fields){source.value=target.value=actions.value="";return}
  source.value=fields.source.join("\n");target.value=fields.target.join("\n");actions.value=fields.actions.join("\n");
 };
 const schedulePreview=()=>{
  clearTimeout(previewTimer);previewRequest?.abort();preview.textContent="";const value=raw.value;
  previewTimer=setTimeout(async()=>{
   const controller=new AbortController();previewRequest=controller;
   try{
    const response=await fetch(endpoint+"preview",{method:"POST",credentials:"same-origin",signal:controller.signal,body:new URLSearchParams({csrf:form.elements.csrf.value,rule_text:value})});
    if(response.redirected)throw Error("Sign in again to preview the rule.");
    if(!response.ok){const doc=new DOMParser().parseFromString(await response.text(),"text/html");throw Error(doc.querySelector("[data-wall-error]")?.textContent.trim()||"Invalid rule")}
    const v=await response.json();if(previewRequest===controller&&!controller.signal.aborted&&raw.value===value&&!life.signal.aborted){preview.textContent="Preview: "+v.prototype;markRuleError(form,"")}
   }catch(e){if(!controller.signal.aborted&&!life.signal.aborted&&raw.value===value){preview.textContent="Preview: "+e.message;markRuleError(form,e.message)}}
  },250);
 };
 const fromFields=()=>{raw.value=joinRuleText(source.value,target.value,actions.value);preset.value="";schedulePreview()};
 listen(raw,"input",()=>{preset.value="";sync();schedulePreview()});
 for(const field of [source,target,actions])listen(field,"input",fromFields);
 listen(preset,"change",()=>{if(preset.value){raw.value=preset.value;sync();schedulePreview()}});
 sync();if(!source.disabled){const advanced=raw.closest("details[data-rule-advanced]");if(advanced)advanced.open=false}schedulePreview();
 const other=form.elements.other,picker=form.querySelector("[data-rule-card-picker]");
 if(other&&picker){
  const results=picker.querySelector("[data-rule-card-results]"),status=picker.querySelector("[data-rule-card-status]");
  const listID="rule-card-results-"+form.dataset.ruleCard;results.id=listID;
  other.setAttribute("role","combobox");other.setAttribute("aria-autocomplete","list");other.setAttribute("aria-controls",listID);other.setAttribute("aria-expanded","false");
  let active=-1;
  const closeList=()=>{clearTimeout(searchTimer);searchRequest?.abort();results.replaceChildren();active=-1;other.setAttribute("aria-expanded","false");other.removeAttribute("aria-activedescendant")};
  const select=(c)=>{other.value=c.id;closeList();status.textContent="Selected: "+c.title+" ("+c.status+")";picker.hidden=false;other.focus();other.dispatchEvent(new Event("change",{bubbles:true}))};
  function activeOption(n){const options=[...results.children];if(!options.length)return;active=(n+options.length)%options.length;for(const [i,o] of options.entries())o.setAttribute("aria-selected",String(i===active));other.setAttribute("aria-activedescendant",options[active].id);options[active].scrollIntoView({block:"nearest"})}
  const search=()=>{
   closeList();picker.hidden=false;status.textContent="Searching cards…";const q=other.value;
   searchTimer=setTimeout(async()=>{
    const controller=new AbortController();searchRequest=controller;
    try{
     const r=await fetch(endpoint+"candidates?"+new URLSearchParams({q}),{credentials:"same-origin",signal:controller.signal});
     if(r.redirected||!r.ok)throw Error("Cannot search cards. Check the expression or sign in again.");
     const rows=await r.json();if(life.signal.aborted||controller.signal.aborted||searchRequest!==controller||other.value!==q)return;
     for(const [i,c] of rows.entries()){
      const button=document.createElement("button");button.type="button";button.id=listID+"-"+i;button.setAttribute("role","option");button.setAttribute("aria-selected","false");button.tabIndex=-1;
      const title=document.createElement("strong"),meta=document.createElement("small");title.textContent=c.title;meta.textContent=c.status+(c.labels?.length?" · "+c.labels.join(", "):"");button.append(title,meta);listen(button,"mousedown",e=>e.preventDefault());listen(button,"click",()=>select(c));results.append(button);
     }
     other.setAttribute("aria-expanded",String(rows.length>0));status.textContent=rows.length?(rows.length===20?"Showing first 20; refine the search.":"Choose a card, or paste its URL or ID."):"No matching cards.";
    }catch(e){if(!life.signal.aborted&&!controller.signal.aborted)status.textContent=e.message}
   },200);
  };
  listen(other,"input",search);listen(other,"focus",()=>{if(!other.value)search()});
  listen(other,"keydown",e=>{
   if(e.key==="Escape"&&other.getAttribute("aria-expanded")==="true"){e.preventDefault();e.stopPropagation();closeList();status.textContent="";return}
   if(e.key==="ArrowDown"||e.key==="ArrowUp"){if(results.children.length){e.preventDefault();activeOption(active<0?(e.key==="ArrowDown"?0:results.children.length-1):active+(e.key==="ArrowDown"?1:-1))}}
   if(e.key==="Enter"&&active>=0&&results.children[active]){e.preventDefault();results.children[active].click()}
  });
  life.signal.addEventListener("abort",()=>{closeList();picker.hidden=true;status.textContent=""},{once:true});
 }
 return ()=>{life.abort();clearTimeout(previewTimer);previewRequest?.abort();clearTimeout(searchTimer);searchRequest?.abort();structured.hidden=true;preview.textContent="";error.hidden=true;error.textContent="";markRuleError(form,"")};
}
