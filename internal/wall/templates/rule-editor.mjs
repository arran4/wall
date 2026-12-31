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
// Do not infer a template from a partial or semantically similar expression.
// Only an exactly matching DSL (apart from surrounding whitespace) selects one.
export function matchingRuleTemplate(options,text,direction=""){
 return options.find(o=>ruleInvalidationParts(o.text).base.trim()===ruleInvalidationParts(text).base.trim()&&o.direction===direction)||null;
}

// Preserve the exact base text and advanced custom clauses; selecting a simple
// invalidation deliberately replaces only that optional section.
export function ruleInvalidationParts(text){
 const m=/^\s*invalidate\s*$/im.exec(text);
 if(!m)return {base:text.trimEnd(),tail:"",choice:"",count:""};
 const base=text.slice(0,m.index).trimEnd(),tail=text.slice(m.index).trim();
 const lines=tail.split(/\r?\n/).map(x=>x.trim()).filter(Boolean);
 const known=["AfterApplied()","Source.NoLongerMatches()","Target.NoLongerMatches()"];
 const bullet=lines.length===2&&lines[1].startsWith("- ")?lines[1].slice(2).trim():"";
 const count=/^AppliedCount\(\)\s*>=\s*([1-9][0-9]*)$/i.exec(bullet)?.[1]||"";
 const choice=count==="1"?"AfterApplied()":count?"count":known.find(x=>x.toLowerCase()===bullet.toLowerCase());
 return {base,tail,choice:choice||"custom",count};
}
export function withRuleInvalidation(text,choice,count="2"){
 const parts=ruleInvalidationParts(text);
 if(choice==="custom")return text;
 const clause=choice==="AfterApplied()"?"AppliedCount() >= 1":choice==="count"?"AppliedCount() >= "+count.trim():choice;
 return parts.base+(clause?"\ninvalidate\n - "+clause:"");
}

// Templates replace conditions/actions but not an explicitly selected lifetime.
// The initial create textarea already contains the explicit one-shot clause,
// and an existing recurring or grouped rule keeps its empty lifetime exactly.
export function withRuleTemplate(current,template){
 const lifetime=ruleInvalidationParts(current).tail;
 return ruleInvalidationParts(template).base+(lifetime?"\n"+lifetime:"");
}

export function markRuleError(form,message,focus=false){
 const raw=form.elements.rule_text;
 raw.removeAttribute("aria-invalid");
 if(!message)return;
 raw.setAttribute("aria-invalid","true");
 const n=Number(/line (\d+)/i.exec(message)?.[1]);
 if(focus){
  form.querySelector('[data-rule-tab="advanced"]')?.click();
  const advanced=raw.closest("details[data-rule-advanced]");if(advanced)advanced.open=true;
  raw.focus();
  if(n){const lines=raw.value.split("\n"),line=lines[n-1]||"",start=lines.slice(0,n-1).reduce((sum,x)=>sum+x.length+1,0);raw.setSelectionRange(start,start+line.length)}
 }
}
let ruleTabSerial=0;
export function openRuleEditor(form){
 const life=new AbortController(),listen=(node,event,fn)=>node.addEventListener(event,fn,{signal:life.signal});
 const raw=form.elements.rule_text,structured=form.querySelector("[data-rule-structured]"),
  preset=form.querySelector("[data-rule-preset]"),preview=form.querySelector("[data-rule-preview]"),error=form.querySelector("[data-rule-error]"),
  tablist=structured.querySelector('[role="tablist"]'),tabs=[...tablist.querySelectorAll("[data-rule-tab]")],
  templatePanel=structured.querySelector('[data-rule-panel="template"]'),advancedPanel=structured.querySelector('[data-rule-panel="advanced"]'),
  rawDetails=raw.closest("details[data-rule-advanced]"),direction=form.elements.direction,dirLabel=form.querySelector("[data-rule-direction]"),
  rawHome=rawDetails.parentNode,dirNext=dirLabel?.nextSibling,dirHome=dirLabel?.parentNode;
 const endpoint="/cards/"+encodeURIComponent(form.dataset.ruleCard)+"/relations/";
 let previewTimer,previewRequest,searchTimer,searchRequest,selectedOther=null;
 const serial=++ruleTabSerial,baseOptions=[...preset.options].slice(1),placeholder=preset.options[0].cloneNode(true),options=[];
 // Direction is part of each create template. Editing an existing rule has
 // immutable source/target endpoints; do not show a synthetic direction.
 preset.replaceChildren(placeholder);
 const groups=direction?[["outgoing","This card changes → another card"],["incoming","Another card changes → this card"]]:[["","Existing source → target"]];
 for(const [dir,label] of groups){
  const group=document.createElement("optgroup");group.label=label;
  baseOptions.forEach((base,i)=>{
   const option=base.cloneNode(true),key=(dir||"edit")+":"+i;
   const item={key,direction:dir,text:base.value,trigger:base.dataset.trigger,guard:base.dataset.guard,action:base.dataset.action,agentRequired:base.dataset.agentRequired==="true"};
   option.value=key;options.push(item);group.append(option);
  });preset.append(group);
 }
 if(dirLabel)advancedPanel.append(dirLabel);
 advancedPanel.append(rawDetails);rawDetails.open=true;
 form.dataset.ruleEnhanced="";structured.hidden=false;error.hidden=true;
 const activate=(name,focus=false)=>{
  for(const tab of tabs){const active=tab.dataset.ruleTab===name;tab.setAttribute("aria-selected",String(active));tab.tabIndex=active?0:-1;const panel=structured.querySelector('[data-rule-panel="'+tab.dataset.ruleTab+'"]');panel.hidden=!active;if(active&&focus)tab.focus()}
 };
 for(const tab of tabs){
  const name=tab.dataset.ruleTab,panel=structured.querySelector('[data-rule-panel="'+name+'"]');tab.id="rule-tab-"+serial+"-"+name;panel.id="rule-panel-"+serial+"-"+name;tab.setAttribute("aria-controls",panel.id);panel.setAttribute("aria-labelledby",tab.id);
  listen(tab,"click",()=>activate(name));
  listen(tab,"keydown",e=>{let i=tabs.indexOf(tab);if(e.key==="ArrowRight")i=(i+1)%tabs.length;else if(e.key==="ArrowLeft")i=(i+tabs.length-1)%tabs.length;else if(e.key==="Home")i=0;else if(e.key==="End")i=tabs.length-1;else return;e.preventDefault();activate(tabs[i].dataset.ruleTab,true)});
 }
 const other=form.elements.other,picker=form.querySelector("[data-rule-card-picker]"),invalidation=form.querySelector("[data-rule-invalidation]"),countInput=form.querySelector("[data-rule-applied-count]"),countLabel=countInput?.closest("label");
 if(invalidation&&form.hasAttribute("data-rule-grouped")){invalidation.disabled=true;form.querySelector("[data-rule-invalidation-note]").textContent="Lifetime is managed by the all-required prerequisite group; members cannot expire independently."}
 const describe=()=>{
  const item=options.find(o=>o.key===preset.value);
  const entered=other?.value.trim(),otherName=selectedOther&&selectedOther.id===entered?selectedOther.title:entered?"Other card (reference entered)":"Choose another card";
  const here=form.dataset.ruleCardTitle||"This card";
  const source=direction?(direction.value==="incoming"?otherName:here):form.dataset.ruleSourceTitle||"Existing source";
  const target=direction?(direction.value==="incoming"?here:otherName):form.dataset.ruleTargetTitle||"Existing target";
  templatePanel.querySelector("[data-rule-flow]").textContent=source+" → "+target;
  templatePanel.querySelector("[data-rule-trigger]").textContent=item?.trigger||"Custom rule — inspect Advanced DSL.";
  templatePanel.querySelector("[data-rule-guard]").textContent=item?.guard||"See exact DSL.";
  templatePanel.querySelector("[data-rule-action]").textContent=item?.action||"See exact DSL.";
  templatePanel.querySelector("[data-rule-agent-required]").hidden=!item?.agentRequired;
 };
 const sync=()=>{const parts=ruleInvalidationParts(raw.value);preset.value=matchingRuleTemplate(options,parts.base,direction?.value||"")?.key||"";if(invalidation)invalidation.value=parts.choice;if(countInput){const customCount=parts.choice==="count";countLabel.hidden=!customCount;countInput.disabled=!customCount||invalidation.disabled;countInput.required=customCount&&!invalidation.disabled;if(customCount&&parts.count&&countInput.value!==parts.count)countInput.value=parts.count}describe()};
 const schedulePreview=()=>{
  clearTimeout(previewTimer);previewRequest?.abort();preview.textContent="";const value=raw.value;
  previewTimer=setTimeout(async()=>{
   const controller=new AbortController();previewRequest=controller;
   try{
    const response=await fetch(endpoint+"preview",{method:"POST",credentials:"same-origin",signal:controller.signal,body:new URLSearchParams({csrf:form.elements.csrf.value,rule_text:value})});
    if(response.redirected)throw Error("Sign in again to preview the rule.");
    if(!response.ok){const doc=new DOMParser().parseFromString(await response.text(),"text/html");throw Error(doc.querySelector("[data-wall-error]")?.textContent.trim()||"Invalid rule")}
    const v=await response.json();if(previewRequest===controller&&!controller.signal.aborted&&raw.value===value&&!life.signal.aborted){preview.textContent="Preview: "+v.prototype+" · Lifetime: "+(form.hasAttribute("data-rule-grouped")?"Prerequisite group":v.invalidation);markRuleError(form,"")}
   }catch(e){if(!controller.signal.aborted&&!life.signal.aborted&&raw.value===value){preview.textContent="Preview: "+e.message;markRuleError(form,e.message)}}
  },250);
 };
 if(invalidation)listen(invalidation,"change",()=>{if(invalidation.value==="custom"){activate("advanced");raw.focus();return}raw.value=withRuleInvalidation(raw.value,invalidation.value,countInput?.value||"2");raw.dispatchEvent(new Event("input",{bubbles:true}))});
 if(countInput)listen(countInput,"input",()=>{raw.value=withRuleInvalidation(raw.value,"count",countInput.value);schedulePreview()});
 listen(raw,"input",()=>{sync();schedulePreview()});listen(raw,"invalid",()=>activate("advanced"));
 if(direction)listen(direction,"change",sync);
 if(other)listen(other,"input",describe);
 listen(preset,"change",()=>{
  const item=options.find(o=>o.key===preset.value);
  if(!item){describe();activate("advanced");return}
  // Only explicit selection replaces the rule; switching tabs or direction
  // alone never regenerates text or clears custom expressions.
  raw.value=withRuleTemplate(raw.value,item.text);
  if(direction){direction.value=item.direction;direction.dispatchEvent(new Event("change",{bubbles:true}))}
  raw.dispatchEvent(new Event("input",{bubbles:true}));
 });
 sync();activate("template");schedulePreview();
 if(other&&picker){
  const results=picker.querySelector("[data-rule-card-results]"),status=picker.querySelector("[data-rule-card-status]");
  const listID="rule-card-results-"+form.dataset.ruleCard;results.id=listID;
  other.setAttribute("role","combobox");other.setAttribute("aria-autocomplete","list");other.setAttribute("aria-controls",listID);other.setAttribute("aria-expanded","false");
  let active=-1;
  const closeList=()=>{clearTimeout(searchTimer);searchRequest?.abort();results.replaceChildren();active=-1;other.setAttribute("aria-expanded","false");other.removeAttribute("aria-activedescendant")};
  const select=(c)=>{selectedOther=c;other.value=c.id;describe();closeList();status.textContent="Selected: "+c.title+" ("+c.status+")";picker.hidden=false;other.focus();other.dispatchEvent(new Event("change",{bubbles:true}))};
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
 return ()=>{
  life.abort();clearTimeout(previewTimer);previewRequest?.abort();clearTimeout(searchTimer);searchRequest?.abort();
  // Restore native markup and the very same raw control node before the
  // outer dialog returns to the page. No copy of its value is discarded.
  rawHome.insertBefore(rawDetails,structured);rawDetails.open=true;
  if(dirLabel&&dirHome)dirHome.insertBefore(dirLabel,dirNext?.parentNode===dirHome?dirNext:null);
  delete form.dataset.ruleEnhanced;structured.hidden=true;preview.textContent="";error.hidden=true;error.textContent="";markRuleError(form,"");
  preset.replaceChildren(placeholder,...baseOptions);
 };
}
