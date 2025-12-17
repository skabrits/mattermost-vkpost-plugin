docker build . -f Dockerfile.plugin -t mm-vkpost-plugin
docker create --name artif  mm-vkpost-plugin
docker cp artif:/bundle/mattermost-vkpost-plugin.tar.gz ./mattermost-vkpost-plugin.tar.gz
docker rm artif