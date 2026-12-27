const assert=require('node:assert/strict');
const {readFileSync}=require('node:fs');
const {spawnSync}=require('node:child_process');

// Never expose the PAT in argv, a clone URL, git config files or captured output.
module.exports=function gitCheck(dir, direct, suffix){
  const url=new URL(direct);
  assert.equal(url.origin,'http://gitlab.localhost:8929');
  assert.match(url.pathname,/^\/synapse-demo\/p-[0-9a-f]{32}\/?$/);
  const token=readFileSync(dir+'/git-token','utf8');
  const env={PATH:process.env.PATH,HOME:dir,GIT_CONFIG_NOSYSTEM:'1',GIT_TERMINAL_PROMPT:'0',
    GIT_CONFIG_COUNT:'2',GIT_CONFIG_KEY_0:'http.extraHeader',
    GIT_CONFIG_VALUE_0:'Authorization: Basic '+Buffer.from('oauth2:'+token).toString('base64'),
    GIT_CONFIG_KEY_1:'http.followRedirects',GIT_CONFIG_VALUE_1:'false'};
  function git(args,ok=true,cwd=dir+'/repo'){
    const r=spawnSync('git',args,{cwd,env,timeout:30000,stdio:'pipe'});
    assert.notEqual(r.status,null);
    assert.equal(r.status===0,ok,'git '+args[0]+' status '+r.status);
  }
  git(['clone',url.origin+url.pathname.replace(/\/$/,'')+'.git','repo'],true,dir);
  git(['-c','user.name=Different Author','-c','user.email=author@example.org','commit','--allow-empty','-m','FT11']);
  return {
    push(ok){git(['push','origin','HEAD:refs/heads/ft11-'+suffix],ok);},
    protected(){git(['push','origin','HEAD:refs/heads/main'],false);},
    read(ok){git(['ls-remote','origin'],ok);},
    commit(){git(['-c','user.name=Author','-c','user.email=author@example.org','commit','--allow-empty','-m','FT11 denial']);}
  };
};
