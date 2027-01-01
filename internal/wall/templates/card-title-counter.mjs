// An append-only count from the authorized whole-card snapshot, excluding
// the viewer's posts. A high-water mark makes repeat and older snapshots
// harmless, including reconnects and paginated/tab views.
export function createCardTitleCounter(){
 let card="",latest=0,baseline=0;
 return {
  observe(id,count,active){
   if(!id){card="";latest=baseline=0;return}
   if(!Number.isSafeInteger(count)||count<0)return;
   if(id!==card){card=id;latest=baseline=count;return}
   latest=Math.max(latest,count);
   if(active)baseline=latest;
  },
  acknowledge(){baseline=latest},
  title(base){const n=latest-baseline;return (card&&n>0?"("+n+") ":"")+base+" · Wall"},
 };
}
